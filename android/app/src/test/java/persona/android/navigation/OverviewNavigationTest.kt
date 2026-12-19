package persona.android.navigation

import androidx.navigation3.runtime.NavKey
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import java.io.File
import org.junit.Test
import persona.core.navigation.AssistantRoute
import persona.core.navigation.OverviewRoute
import persona.core.navigation.TodoDetailRoute
import persona.feature.assistant.AssistantSidebarShade

class OverviewNavigationTest {

    @Test fun overviewRouteIsRetainedSidebarPlaceWithCanonicalShadeAndHostId() {
        assertTrue(retainsSidebarComposition(OverviewRoute))
        assertTrue(isSidebarPlaceRoot(OverviewRoute))
        assertEquals(OverviewRoute, placeRootFor(OverviewRoute))
        assertEquals("overview", sidebarHostId(OverviewRoute))
        assertEquals(AssistantSidebarShade.Overview, sidebarShadeKey(OverviewRoute))
    }

    @Test fun regularWidthAndCompactFoldPreserveOverviewHostAndBackToMainChat() {
        val assistantStack = mutableListOf<NavKey>(AssistantRoute)
        val hosts = SidebarRootHosts(assistantStack)
        val pageRoots = SidebarPageRoots()
        val window = SidebarPlaceWindow()

        // Regular width: switch cleanly to Overview root, drill into a Todo, then fold to compact phone.
        window.noteSize(900f, 700f)
        val step = pageRoots.select(OverviewRoute, emptyList())
        pageRoots.markOpenedAsRoot(OverviewRoute)
        hosts.activate(step.root, step.stack)
        assertEquals("overview", hosts.currentId())
        assertEquals(listOf<NavKey>(OverviewRoute), hosts.current.toList())

        val drilled = pageRoots.drill(TodoDetailRoute("t-1"), hosts.current.drop(1))
        hosts.activate(drilled.root, drilled.stack)
        assertEquals(listOf<NavKey>(OverviewRoute, TodoDetailRoute("t-1")), hosts.current.toList())

        // Folding to compact inserts AssistantRoute underneath the retained Overview host.
        hosts.foldOntoConversation()
        assertEquals(listOf<NavKey>(AssistantRoute, OverviewRoute, TodoDetailRoute("t-1")), hosts.current.toList())

        // Popping drill leaves [AssistantRoute, OverviewRoute]; Back from compact prefix returns to AssistantRoute.
        hosts.current.removeAt(hosts.current.lastIndex)
        assertTrue(hosts.backFromCompactPrefix(regular = false))
        assertEquals(SidebarRootHosts.CONVERSATION, hosts.currentId())
        assertEquals(listOf<NavKey>(AssistantRoute), hosts.current.toList())

        // Unfolding back to regular leaves conversation intact without losing retained Overview host.
        assertFalse(hosts.unfoldPrefixedPlace())
    }

    @Test fun rootSidebarWiresOverviewCountAlongsideOverviewDot() {
        val rootSource = generateSequence(File(System.getProperty("user.dir"))) { it.parentFile }
            .map { File(it, "android/app/src/main/java/persona/android/ui/Root.kt") }
            .first { it.isFile }
            .readText()
        val overviewCallLine = rootSource.lines().single { "onOverview = {" in it }
        assertTrue(overviewCallLine, "overviewCount = agentNeeds" in overviewCallLine)
        assertTrue(overviewCallLine, "overviewDot = needsYou.total > 0" in overviewCallLine)
    }
}
