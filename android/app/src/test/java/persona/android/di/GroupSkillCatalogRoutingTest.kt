package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.SkillCatalogApi
import persona.core.contracts.api.SkillCatalogEntry
import persona.core.contracts.api.SkillCatalogResponse
import persona.core.hub.HubError
import persona.core.hub.HubFailure

class GroupSkillCatalogRoutingTest {
    @Test fun routesSessionAndAssistantSkillQueriesToOwningHubWithNormalizedMachineIds() = runBlocking {
        val primaryCalls = mutableListOf<String>()
        val secondaryCalls = mutableListOf<String>()
        val secondaryGroup = GroupNames("g0a1b2c3d")

        val primaryApi = object : SkillCatalogApi {
            override suspend fun sessionSkills(machineId: String, sessionId: String): SkillCatalogResponse {
                primaryCalls += "session:$machineId:$sessionId"
                return SkillCatalogResponse(1, listOf(SkillCatalogEntry("p1", "primary-skill", source = "user")), complete = true)
            }

            override suspend fun assistantSkills(
                machineId: String,
                sessionId: String?,
                launcher: String?,
                manager: String?,
            ): SkillCatalogResponse {
                primaryCalls += "assistant:$machineId:${sessionId.orEmpty()}:${launcher.orEmpty()}:${manager.orEmpty()}"
                return SkillCatalogResponse(1, listOf(SkillCatalogEntry("pa1", "primary-assistant", source = "user")), complete = true)
            }
        }

        val secondaryRawApi = object : SkillCatalogApi {
            override suspend fun sessionSkills(machineId: String, sessionId: String): SkillCatalogResponse {
                secondaryCalls += "session:$machineId:$sessionId"
                return SkillCatalogResponse(1, listOf(SkillCatalogEntry("s1", "secondary-skill", source = "project")), complete = false)
            }

            override suspend fun assistantSkills(
                machineId: String,
                sessionId: String?,
                launcher: String?,
                manager: String?,
            ): SkillCatalogResponse {
                secondaryCalls += "assistant:$machineId:${sessionId.orEmpty()}:${launcher.orEmpty()}:${manager.orEmpty()}"
                return SkillCatalogResponse(1, listOf(SkillCatalogEntry("sa1", "secondary-assistant", source = "project")), complete = true)
            }
        }

        val secondaryGrouped = secondaryRawApi.inGroup(secondaryGroup)
        val routed = routedSkillCatalog { machineId ->
            when {
                secondaryGroup.owns(machineId) -> secondaryGrouped
                machineId == "mac-primary" -> primaryApi
                else -> null
            }
        }

        val secondaryMachine = secondaryGroup.machineId("work-box")
        assertEquals("primary-skill", routed.sessionSkills("mac-primary", "s-main")?.skills?.single()?.name)
        assertEquals("secondary-skill", routed.sessionSkills(secondaryMachine, "s-work")?.skills?.single()?.name)
        assertEquals(
            "secondary-assistant",
            routed.assistantSkills(secondaryMachine, "conv-2", "codex", "mgr-work")?.skills?.single()?.name,
        )

        assertEquals(listOf("session:mac-primary:s-main"), primaryCalls)
        assertEquals(
            listOf(
                "session:work-box:s-work",
                "assistant:work-box:conv-2:codex:mgr-work",
            ),
            secondaryCalls,
        )

        try {
            routed.sessionSkills("unknown@ghosthub", "s-x")
            fail("Expected unknown hub machine to fail as offline")
        } catch (failure: HubFailure) {
            assertEquals(HubError.NoNetwork, failure.kind)
        }
    }
}
