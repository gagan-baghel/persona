package persona.android.navigation

import androidx.navigation3.runtime.NavKey
import org.junit.Assert.*
import org.junit.Test
import persona.core.navigation.AgentsRoute
import persona.core.navigation.AppTab
import persona.core.navigation.AssistantRoute
import persona.core.navigation.InboxRoute
import persona.feature.inbox.InboxEventRoute
import persona.feature.inbox.collab.CollabGroupsRoute
import persona.feature.inbox.collab.CollabThreadRoute

class CollabNavigationTest {
    private val groups = CollabGroupsRoute("pairing/assistant")
    private val thread = CollabThreadRoute(groups.owner, "group")

    @Test fun theGroupAndThreadBelongToInboxWithoutOpeningLarkOrAgents() {
        val stack = mutableListOf<NavKey>(AssistantRoute, InboxRoute)
        val agents = mutableListOf<NavKey>(AgentsRoute)
        val stacks = mapOf(AppTab.Persona to stack, AppTab.Agents to agents)
        var selected = AppTab.Persona
        val navigator = AppNavigator(stacks, { selected }, { selected = it })
        for (route in listOf(groups, thread)) {
            navigator.navigate(route)
            assertEquals(route, detailOf(stack))
            assertEquals(InboxRoute, placeRootFor(route))
            assertTrue(assistantPanePolicy(selected, stack, regular = true, widePhone = false).singleRightStack)
            assertTrue(assistantPanePolicy(selected, stack, regular = false, widePhone = true).keepWidePhoneListDetail)
        }
        navigator.back()
        assertEquals(groups, stack.last())
        navigator.back()
        assertEquals(InboxRoute, stack.last())
        assertEquals(AppTab.Persona, selected)
        assertEquals(listOf(AgentsRoute), agents)
        assertNotEquals(thread, thread.copy(owner = "different/assistant"))
        assertNotEquals(thread, thread.copy(owner = "pairing/other"))
    }

    @Test fun reopeningFromTheWideInboxRevealsTheSameListOnlyOnce() {
        val hosts = SidebarRootHosts(mutableListOf(AssistantRoute, InboxRoute, groups, thread))
        val roots = SidebarPageRoots()
        val window = SidebarPlaceWindow().apply { noteSize(860f, 410f) }
        assertFalse(window.openPlace(groups.copy(owner = "another/assistant"), roots, hosts, hosts::activate) {})
        assertEquals(thread, hosts.current.last())
        assertTrue(window.openPlace(groups, roots, hosts, hosts::activate) {})
        assertEquals(listOf(AssistantRoute, InboxRoute, groups), hosts.current.toList())
        val navigator = AppNavigator(mapOf(AppTab.Persona to hosts.current), { AppTab.Persona }, {})
        navigator.back()
        assertEquals(InboxRoute, hosts.current.last())
    }

    @Test fun reopeningAfterAnInboxEventDoesNotStackAnotherCopyOfTheGroupList() {
        val hosts = SidebarRootHosts(mutableListOf(AssistantRoute, InboxRoute))
        val roots = SidebarPageRoots()
        val window = SidebarPlaceWindow().apply { noteSize(860f, 410f) }
        val navigator = AppNavigator(mapOf(AppTab.Persona to hosts.current), { AppTab.Persona }, {},
            openPlace = { window.openPlace(it, roots, hosts, hosts::activate) {} })
        val event = InboxEventRoute("item")
        listOf(groups, thread, event).forEach { navigator.navigate(it) }
        assertEquals(listOf(AssistantRoute, InboxRoute, groups, thread, event), hosts.current.toList())
        navigator.navigate(groups)
        assertEquals(listOf(AssistantRoute, InboxRoute, groups), hosts.current.toList())
        navigator.back()
        assertEquals(InboxRoute, hosts.current.last())
    }

    @Test fun anotherInboxBoundaryNeverRevealsAnOlderList() {
        val hosts = SidebarRootHosts(mutableListOf(AssistantRoute, InboxRoute, groups, thread, InboxRoute, InboxEventRoute("new")))
        val before = hosts.current.toList()
        val window = SidebarPlaceWindow().apply { noteSize(860f, 410f) }
        assertFalse(window.openPlace(groups, SidebarPageRoots(), hosts, hosts::activate) {})
        assertEquals(before, hosts.current)
    }

    @Test fun openingAThreadAfterFoldingRetainsItsGroupList() {
        val hosts = SidebarRootHosts(mutableListOf(AssistantRoute))
        val roots = SidebarPageRoots()
        hosts.activate(InboxRoute, listOf(InboxRoute, groups))
        hosts.foldOntoConversation()
        val window = SidebarPlaceWindow().apply { noteSize(400f, 800f) }
        assertFalse(window.openPlace(thread, roots, hosts, hosts::activate) {})
        assertEquals(listOf(AssistantRoute, InboxRoute, groups), hosts.current.toList())
    }
}
