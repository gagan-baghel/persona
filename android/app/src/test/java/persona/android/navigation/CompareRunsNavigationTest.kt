package persona.android.navigation

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.android.di.GroupNames
import persona.android.di.inGroup
import persona.android.di.routedFiles
import persona.android.ui.resolveHubPage
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewScope
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.Session
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.SessionFiles
import persona.core.navigation.AppTab
import persona.core.navigation.CompareRunsRoute
import persona.core.navigation.HubLinks
import persona.core.navigation.HubPage
import persona.core.navigation.ResolvedRoute
import persona.core.navigation.RouteInput
import persona.core.navigation.Router

class CompareRunsNavigationTest {
    @Test fun compareLinkAndRouteResolveToAgentsTabAndDetailPane() {
        val parsed = HubLinks.parse(
            "https://hub.example.com/compare/cmp-42",
            listOf(HubLinks.Hub("h1", listOf("https://hub.example.com"))),
        )
        assertEquals(HubLinks.Result.Page(HubPage.Screen(CompareRunsRoute("cmp-42")), "h1"), parsed)

        val router = Router()
        val internal = router.parse(RouteInput.Internal(CompareRunsRoute("cmp-42")))
        assertEquals(AppTab.Agents, internal?.tab)
        assertEquals(CompareRunsRoute("cmp-42"), internal?.key)
        assertNull(router.parse(RouteInput.Internal(CompareRunsRoute("   "))))

        val resolved = resolveHubPage(
            page = HubPage.Screen(CompareRunsRoute("cmp-42")),
            namespace = null,
            sessions = emptyList(),
            assistant = AssistantSnapshot(),
        )
        assertEquals(AppTab.Agents, resolved?.tab)
        assertEquals(CompareRunsRoute("cmp-42"), resolved?.key)
        assertTrue(isDetailDestination(CompareRunsRoute("cmp-42")))
    }

    @Test fun sessionFilesAndCreationWrappersForwardReviewAndOperationAcrossGroups() = runBlocking {
        val reviewedMachines = mutableListOf<String>()
        val rawFiles = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = throw UnsupportedOperationException()
            override suspend fun file(machineId: String, cwd: String, path: String) = throw UnsupportedOperationException()
            override suspend fun status(machineId: String, cwd: String) = throw UnsupportedOperationException()
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = throw UnsupportedOperationException()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = throw UnsupportedOperationException()
            override suspend fun show(machineId: String, cwd: String, hash: String) = throw UnsupportedOperationException()
            override suspend fun stat(machineId: String, cwd: String, paths: List<String>) = throw UnsupportedOperationException()
            override fun reviewsChanges(machineId: String): Boolean {
                reviewedMachines += "check:$machineId"
                return machineId == "m1"
            }
            override suspend fun review(machineId: String, cwd: String, target: GitReviewTargetSpec): GitReview {
                reviewedMachines += "review:$machineId:$cwd:${target.scope}"
                return GitReview(root = cwd, scope = target.scope)
            }
        }

        val names = GroupNames("g12345678")
        val grouped = rawFiles.inGroup(names)
        val mergedMachine = names.machineId("m1")
        assertTrue(grouped.reviewsChanges(mergedMachine))
        val review = grouped.review(mergedMachine, "/wt/1", GitReviewTargetSpec(scope = GitReviewScope.BRANCH))
        assertEquals("/wt/1", review.root)
        assertEquals(listOf("check:m1", "review:m1:/wt/1:branch"), reviewedMachines)

        val routed = routedFiles { id -> if (id == mergedMachine) grouped else null }
        assertTrue(routed.reviewsChanges(mergedMachine))
        assertFalse(routed.reviewsChanges("unknown"))
        assertEquals("/wt/2", routed.review(mergedMachine, "/wt/2").root)

        val rawCreation = object : AgentCreationService {
            override val scope = "g2"
            var lastOpMachine: String? = null
            override suspend fun launchers(machineId: String): List<AgentLauncher> = emptyList()
            override suspend fun directories(machineId: String, path: String) = AgentDirectories(path)
            override suspend fun start(request: AgentStartRequest, operationId: String) = AgentStartResult.Pending
            override suspend fun operation(operationId: String) = AgentStartResult.Pending
            override suspend fun operation(operationId: String, machineId: String): AgentStartResult {
                lastOpMachine = machineId
                return AgentStartResult.Created(Session(machineId = machineId, sessionId = "s-op"))
            }
        }
        val groupedCreation = rawCreation.inGroup(names)
        val opResult = groupedCreation.operation("op-1", mergedMachine) as AgentStartResult.Created
        assertEquals("m1", rawCreation.lastOpMachine)
        assertEquals(mergedMachine, opResult.session.machineId)
    }
}
