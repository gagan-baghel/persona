package persona.core.domain.navigation

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SIDEBAR_PAGES_MAX
import persona.core.contracts.api.SidebarPageGroup
import persona.core.contracts.api.SidebarPrefs
import persona.core.contracts.api.canonicalSidebarPageKey

class SidebarPagesTest {
    private data class Page(
        val key: String,
        val group: SidebarPageGroup? = null,
    )

    @Test fun publishingNeedsAnExplicitLocationAndOmissionsAlwaysWin() {
        val keys = listOf("home", "published", "todos", "settings")
        fun arrange(prefs: SidebarPrefs, omitted: List<String> = emptyList()) =
            arrangeSidebarPages(keys, prefs, { it }, sidebarOmitted = omitted)

        val reordered = SidebarPrefs(order = listOf("todos", "published", "home"))
        assertEquals(listOf("settings"), arrange(SidebarPrefs.Empty).more)
        assertEquals(listOf("settings"), arrange(reordered).more)
        val shown = reordered.withSidebarPageShown("published", true)
        assertEquals(listOf("todos", "published", "home"), arrange(shown).shown)
        assertEquals(listOf("published", "settings"), arrange(reordered.withSidebarPageShown("published", false)).more)
        assertEquals(arrange(shown), arrange(reordered.withSidebarPageGroup("published", "")))
        assertEquals(arrange(reordered), arrange(shown, listOf("published")))
    }

    @Test fun omissionsMaskOnlyDrawerEntriesWithoutChangingPlacementOrAvailablePages() {
        val work = SidebarPageGroup("work", "Work")
        val pages = listOf(Page("home"), Page("inbox"), Page("todos"), Page("kb"), Page("p:ext/a", work), Page("settings"))
        val prefs = SidebarPrefs(shown = listOf("inbox"), hidden = listOf("todos", "kb", "settings"), assign = mapOf("inbox" to "work"))
        val omitted = listOf("home", "inbox", "extension:ext/a", "kb", "settings")
        val drawer = arrangeSidebarSections(pages, prefs, { it.key }, { it.group }, sidebarOmitted = omitted)
        assertTrue(drawer.sections.all { it.pages.isEmpty() })
        assertEquals(listOf("todos", "settings"), drawer.more.map { it.key })
        val unmasked = arrangeSidebarSections(pages, prefs, { it.key }, { it.group })
        assertEquals(listOf("home", "inbox", "p:ext/a"), unmasked.sections.flatMap { it.pages }.map { it.key })
        assertEquals(listOf("todos", "kb", "settings"), unmasked.more.map { it.key })
        assertEquals(pages.map { it.key }, orderedSidebarPages(pages.map { it.key }, prefs.order))
    }

    @Test fun orderedSidebarPagesInsertsNewPagesBeforeDefaultSuccessorAndKeepsSettingsLast() {
        val defaults = listOf("home", "inbox", "todos", "routines", "p:ext/new", "settings")
        val savedOrder = listOf("todos", "inbox", "settings", "gone-page")
        // New key `home` lands immediately before its default successor `inbox`.
        assertEquals(
            listOf("todos", "home", "inbox", "routines", "p:ext/new", "settings"),
            orderedSidebarPages(defaults, savedOrder),
        )
        assertEquals(defaults, orderedSidebarPages(defaults, emptyList()))
        assertEquals(
            listOf("todos", "home", "inbox", "routines", "p:ext/new", "settings"),
            orderedSidebarPages(defaults, listOf("todos", "todos", "inbox", "settings")),
        )
    }

    @Test fun reorderingAvailablePagesKeepsTheSavedPositionOfADisabledPage() {
        val original = SidebarPrefs(
            order = listOf("inbox", "health", "todos", "routines", "kb", "settings"),
            hidden = listOf("health"),
            assign = mapOf("kb" to ""),
        )
        val afterReorder = original.withSidebarPageOrder(listOf("inbox", "kb", "todos", "routines", "settings"))
        assertEquals(original.copy(order = listOf("inbox", "health", "kb", "todos", "routines", "settings")), afterReorder)

        val available = listOf("inbox", "todos", "routines", "kb", "health", "p:notes/new", "settings")
        assertEquals(
            listOf("inbox", "health", "kb", "todos", "routines", "p:notes/new", "settings"),
            orderedSidebarPages(available, afterReorder.order),
        )
    }

    @Test fun reorderingPrefersAvailablePagesToTheLastAbsentKeysAtTheServerLimit() {
        val previouslyAvailable = List(SIDEBAR_PAGES_MAX - 2) { "p:old$it/page" }
        val original = SidebarPrefs(order = listOf("inbox") + previouslyAvailable + "todos")
        val next = original.withSidebarPageOrder(listOf("todos", "todos", "inbox", "p:notes/new"))
        assertEquals(
            listOf("todos") + previouslyAvailable.dropLast(1) + listOf("inbox", "p:notes/new"),
            next.order,
        )
        assertEquals(SIDEBAR_PAGES_MAX, next.order.size)
    }

    @Test fun defaultVisibilityMatchesWebSingleSourceOfTruth() {
        val finance = SidebarPageGroup("finance", "Finance")
        val pages = listOf(
            Page("home"),
            Page("inbox"),
            Page("todos"),
            Page("routines"),
            Page("kb"),
            Page("health"),
            Page("starred"),
            Page("messages"),
            Page("machines"),
            Page("p:ungrouped/1"),
            Page("p:fin/1", finance),
            Page("p:fin/2", finance),
            Page("p:fin/3", finance),
            Page("p:fin/4", finance),
            Page("settings"),
        )
        val listed = inSidebarList(pages, SidebarPrefs.Empty, { it.key }, { it.group })
        // Only TOP_PAGES + first EXTENSION_CAP (3) grouped extensions stay in the list by default.
        assertEquals(setOf("home", "inbox", "todos", "p:fin/1", "p:fin/2", "p:fin/3"), listed)
        assertFalse("routines" in listed)
        assertFalse("kb" in listed)
        assertFalse("health" in listed)
        assertFalse("starred" in listed)
        assertFalse("messages" in listed)
        assertFalse("machines" in listed)
        assertFalse("p:ungrouped/1" in listed)
        assertFalse("p:fin/4" in listed)
        assertFalse("settings" in listed)

        // Bare-key overload treats pages as ungrouped (same as Web inList(string[], prefs)).
        assertEquals(
            setOf("home", "inbox", "todos"),
            inSidebarList(pages.map { it.key }, SidebarPrefs.Empty),
        )

        // Removing the finance group folds its default extension pages under More as well.
        val removedFinance = SidebarPrefs(removed = listOf("finance"))
        val afterRemove = inSidebarList(pages, removedFinance, { it.key }, { it.group })
        assertEquals(setOf("home", "inbox", "todos"), afterRemove)

        // Explicitly shown or group-assigned extensions count toward EXTENSION_CAP before undecided grouped ones.
        val explicitThree = SidebarPrefs(shown = listOf("p:ungrouped/1", "p:fin/3", "p:fin/4"))
        val listedExplicit = inSidebarList(pages, explicitThree, { it.key }, { it.group })
        assertEquals(setOf("home", "inbox", "todos", "p:ungrouped/1", "p:fin/3", "p:fin/4"), listedExplicit)
        assertFalse("p:fin/1" in listedExplicit)
        assertFalse("p:fin/2" in listedExplicit)

        // Hiding a top page or grouped extension moves it under More and frees a grouped slot.
        val hiddenSome = SidebarPrefs(hidden = listOf("todos", "p:fin/1"))
        val afterHide = inSidebarList(pages, hiddenSome, { it.key }, { it.group })
        assertEquals(setOf("home", "inbox", "p:fin/2", "p:fin/3", "p:fin/4"), afterHide)
    }

    @Test fun settingsIsConfigurableNotLockedAndPreservesLegacyPrefs() {
        val pages = listOf(
            Page("inbox"),
            Page("todos"),
            Page("routines"),
            Page("settings"),
        )
        // Fresh default: Settings waits under More.
        val initial = arrangeSidebarSections(pages, SidebarPrefs.Empty, { it.key }, { it.group })
        assertEquals(listOf("inbox", "todos"), initial.sections.single().pages.map { it.key })
        assertEquals(listOf("routines", "settings"), initial.more.map { it.key })

        // Toggling Settings ON puts it in the main sidebar list.
        val shownSettings = SidebarPrefs.Empty.withSidebarPageShown(SIDEBAR_SETTINGS_PAGE, true)
        assertEquals(listOf("settings"), shownSettings.shown)
        assertTrue(SIDEBAR_SETTINGS_PAGE in inSidebarList(pages, shownSettings, { it.key }, { it.group }))

        // Toggling Settings OFF hides it again.
        val hiddenSettings = shownSettings.withSidebarPageShown(SIDEBAR_SETTINGS_PAGE, false)
        assertEquals(listOf("settings"), hiddenSettings.hidden)
        assertFalse(SIDEBAR_SETTINGS_PAGE in inSidebarList(pages, hiddenSettings, { it.key }, { it.group }))

        // Moving previously hidden Settings into a custom group clears hidden and places it in that group (Web parity).
        val withGroup = hiddenSettings.copy(
            groups = listOf(SidebarPageGroup("", null), SidebarPageGroup("u:daily", "Daily")),
        ).withSidebarPageGroup(SIDEBAR_SETTINGS_PAGE, "u:daily")
        assertFalse(SIDEBAR_SETTINGS_PAGE in withGroup.hidden)
        assertEquals("u:daily", withGroup.assign[SIDEBAR_SETTINGS_PAGE])
        val grouped = arrangeSidebarSections(pages, withGroup, { it.key }, { it.group })
        assertEquals(listOf("inbox", "todos"), grouped.sections[0].pages.map { it.key })
        assertEquals(listOf("settings"), grouped.sections[1].pages.map { it.key })
        assertEquals(listOf("routines"), grouped.more.map { it.key })

        // Legacy `assign: { settings: "" }` keeps Settings visible in Pages (Web #19696 parity).
        val legacyAssigned = SidebarPrefs(assign = mapOf("settings" to ""))
        val legacyArranged = arrangeSidebarSections(pages, legacyAssigned, { it.key }, { it.group })
        assertEquals(listOf("inbox", "todos", "settings"), legacyArranged.sections.single().pages.map { it.key })
        assertEquals(listOf("routines"), legacyArranged.more.map { it.key })

        // Hiding EVERY page leaves all pages under More so Settings stays reachable there.
        val allHidden = SidebarPrefs(hidden = listOf("inbox", "todos", "routines", "settings"))
        val arrangedAllHidden = arrangeSidebarSections(pages, allHidden, { it.key }, { it.group })
        assertTrue(arrangedAllHidden.sections.all { it.pages.isEmpty() })
        assertEquals(listOf("inbox", "todos", "routines", "settings"), arrangedAllHidden.more.map { it.key })
    }

    @Test fun arrangeSidebarSectionsHandlesCustomExtensionAndRemovedGroups() {
        val finance = SidebarPageGroup("finance", "Finance")
        val tools = SidebarPageGroup("tools", "Tools")
        val pages = listOf(
            Page("inbox"),
            Page("health"),
            Page("routines"),
            Page("p:fin/budget", finance),
            Page("p:tool/calc", tools),
            Page("p:ext/3"),
            Page("p:ext/4"),
            Page("settings"),
        )

        val prefs = SidebarPrefs(
            order = listOf("routines", "inbox", "health", "p:fin/budget", "p:tool/calc", "p:ext/3", "p:ext/4", "settings"),
            shown = listOf("p:ext/3"),
            hidden = listOf("routines"),
            groups = listOf(
                SidebarPageGroup("u:life", "Life"),
                SidebarPageGroup("", null),
                SidebarPageGroup("finance", "Money"),
            ),
            assign = mapOf(
                "health" to "u:life",
                "settings" to "u:life",
                "inbox" to "u:missing", // unknown group: falls back to ""
            ),
            removed = listOf("tools"),
        )

        val groups = sidebarPageGroups(pages, prefs) { it.group }
        assertEquals(
            listOf(
                SidebarPageGroup("u:life", "Life"),
                SidebarPageGroup("", null),
                SidebarPageGroup("finance", "Money"),
            ),
            groups,
        )

        val arranged = arrangeSidebarSections(pages, prefs, { it.key }, { it.group })
        assertEquals(listOf("routines", "p:tool/calc", "p:ext/4"), arranged.more.map { it.key })
        assertEquals(3, arranged.sections.size)
        assertEquals("u:life", arranged.sections[0].id)
        assertEquals(listOf("health", "settings"), arranged.sections[0].pages.map { it.key })
        assertEquals("", arranged.sections[1].id)
        assertEquals(listOf("inbox", "p:ext/3"), arranged.sections[1].pages.map { it.key })
        assertEquals("finance", arranged.sections[2].id)
        assertEquals("Money", arranged.sections[2].title)
        assertEquals(listOf("p:fin/budget"), arranged.sections[2].pages.map { it.key })
    }

    @Test fun sidebarPrefMutationHelpersUpdateOrderShownGroupsAndAssignments() {
        var prefs = SidebarPrefs.Empty

        prefs = prefs.withSidebarPageShown("routines", false)
        assertEquals(listOf("routines"), prefs.hidden)
        prefs = prefs.withSidebarPageShown("routines", true)
        assertEquals(listOf("routines"), prefs.shown)
        assertTrue(prefs.hidden.isEmpty())

        // withTurnedOnSidebarPage shows undecided pages and respects existing placement.
        val turnedOn = SidebarPrefs.Empty.withTurnedOnSidebarPage("messages")
        assertEquals(listOf("messages"), turnedOn.shown)
        val alreadyHidden = SidebarPrefs(hidden = listOf("messages")).withTurnedOnSidebarPage("messages")
        assertEquals(listOf("messages"), alreadyHidden.hidden)
        assertTrue(alreadyHidden.shown.isEmpty())

        val added = prefs.withSidebarGroupAdded(listOf("", "finance"), "  My Group  ")
        assertNotNull(added)
        val (withGroup, groupId) = added!!
        assertTrue(groupId.matches(Regex("^u:[a-z0-9]{1,16}$")))
        assertEquals(listOf("", "finance", groupId), withGroup.groups.map { it.id })

        // User group cannot be renamed to blank; extension group blank restores default title.
        assertEquals(withGroup, withGroup.withSidebarGroupRenamed(listOf("", "finance", groupId), groupId, "   "))
        val renamedExt = withGroup.withSidebarGroupRenamed(listOf("", "finance", groupId), "finance", "Custom")
        assertEquals("Custom", renamedExt.groups.first { it.id == "finance" }.title)
        val restoredExt = renamedExt.withSidebarGroupRenamed(listOf("", "finance", groupId), "finance", "")
        assertNull(restoredExt.groups.first { it.id == "finance" }.title)

        // Move group up and remove group.
        val movedGroup = restoredExt.withSidebarGroupMoved(listOf("", "finance", groupId), groupId, -1)
        assertEquals(listOf("", groupId, "finance"), movedGroup.groups.map { it.id })

        // Assigning a previously hidden page clears hidden and records assign; clearing assign removes it.
        val assigned = movedGroup
            .withSidebarPageShown("health", false)
            .withSidebarPageGroup("health", groupId)
            .withSidebarPageGroup("kb", "finance")
        assertFalse("health" in assigned.hidden)
        assertEquals(groupId, assigned.assign["health"])
        val cleared = assigned.withSidebarPageGroupCleared("health")
        assertFalse("health" in cleared.assign)

        val removedUser = assigned.withSidebarGroupRemoved(groupId)
        assertFalse("health" in removedUser.assign)
        assertTrue(groupId !in removedUser.removed)
        val removedExt = removedUser.withSidebarGroupRemoved("finance")
        assertFalse("kb" in removedExt.assign)
        assertEquals(listOf("finance"), removedExt.removed)
        // Default Pages group cannot be removed.
        assertEquals(removedExt, removedExt.withSidebarGroupRemoved(""))

        // Swap within group updates overall order.
        val all = listOf("inbox", "health", "todos", "settings")
        val movedPage = SidebarPrefs.Empty.withSidebarPageMovedInGroup(all, listOf("inbox", "todos"), "todos", -1)
        assertEquals(listOf("todos", "health", "inbox", "settings"), movedPage.order)

        // Canonical key conversion.
        assertEquals("p:example/usage", canonicalSidebarPageKey("extension:example/usage"))
        assertEquals("p:example/usage", canonicalSidebarPageKey("p:example/usage"))
        assertEquals("inbox", canonicalSidebarPageKey("inbox"))
    }

    @Test fun invalidAssignmentFallsBackToDeclaredExtensionGroupMatchingWeb() {
        val ownGroup = SidebarPageGroup("finance", "Finance")
        val removedGroup = SidebarPageGroup("tools", "Tools")
        val pages = listOf(
            Page("inbox"),
            Page("p:fin/budget", ownGroup),
            Page("p:fin/ledger", ownGroup),
            Page("p:tool/calc", removedGroup),
            Page("settings"),
        )
        val prefs = SidebarPrefs(
            shown = listOf("p:tool/calc", "settings"),
            assign = mapOf(
                // Assigned to a group whose extension is no longer installed -> falls back to `finance`.
                "p:fin/budget" to "gone-ext",
                // Explicitly moved to default Pages ("") -> stays in "" even though it declares `finance`.
                "p:fin/ledger" to "",
                // Both assigned group (`gone-ext`) and declared group (`tools`, removed) invalid -> falls back to "".
                "p:tool/calc" to "gone-ext",
            ),
            removed = listOf("tools"),
        )
        val validIds = setOf("", "finance")
        assertEquals("finance", sidebarGroupForPage("p:fin/budget", "finance", prefs, validIds))
        assertEquals("", sidebarGroupForPage("p:fin/ledger", "finance", prefs, validIds))
        assertEquals("", sidebarGroupForPage("p:tool/calc", "tools", prefs, validIds))

        val arranged = arrangeSidebarSections(pages, prefs, { it.key }, { it.group })
        assertEquals(listOf("", "finance"), arranged.sections.map { it.id })
        assertEquals(listOf("inbox", "p:fin/ledger", "p:tool/calc", "settings"), arranged.sections[0].pages.map { it.key })
        assertEquals(listOf("p:fin/budget"), arranged.sections[1].pages.map { it.key })

        // When prefs.groups omits "", Pages still leads before saved groups (Web pageGroups parity).
        val noPagesListed = SidebarPrefs(groups = listOf(SidebarPageGroup("u:life", "Life")))
        assertEquals(
            listOf("", "u:life", "finance", "tools"),
            sidebarPageGroups(pages, noPagesListed) { it.group }.map { it.id },
        )
    }
}
