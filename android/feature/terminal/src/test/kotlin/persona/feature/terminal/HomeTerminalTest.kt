package persona.feature.terminal

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.HomeShellFailureKind
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalPanes
import persona.core.domain.engines.HostAbilities
import persona.core.domain.engines.canRenameSpace

@OptIn(ExperimentalCoroutinesApi::class)
class HomeTerminalTest {
    private val mainDispatcher = StandardTestDispatcher()

    @Before fun setUp() {
        Dispatchers.setMain(mainDispatcher)
    }

    @After fun tearDown() {
        Dispatchers.resetMain()
    }

    private fun homeListing(
        extraPanes: List<PaneItem> = emptyList(),
        abilities: PaneAbilities = PaneAbilities(rename = true, closeTab = true, closePane = true, homeSpace = true),
    ) = PanesResponse(
        hosts = listOf(
            PaneHost(
                kind = "herdr",
                stream = true,
                control = true,
                newTab = true,
                abilities = abilities,
                workspaces = listOf(
                    PaneSpace(id = "w-ordinary", label = "~", number = 1),
                    PaneSpace(id = "w-home", label = "Persona ~/", number = 2, role = "home"),
                ),
                tabs = listOf(
                    PaneTab(id = "w-ordinary:t1", workspaceId = "w-ordinary", label = "agent", number = 1),
                    PaneTab(id = "w-home:t2", workspaceId = "w-home", label = "logs", number = 2),
                    PaneTab(id = "w-home:t1", workspaceId = "w-home", label = "shell", number = 1),
                    PaneTab(id = "w-home:t3", workspaceId = "w-home", label = "agent-tab", number = 3),
                ),
                panes = listOf(
                    PaneItem(pane = "w-ordinary:p1", terminal = "pane:w-ordinary:p1", tabId = "w-ordinary:t1", workspaceId = "w-ordinary", foreground = "zsh"),
                    PaneItem(pane = "w-home:p2", terminal = "pane:w-home:p2", tabId = "w-home:t2", workspaceId = "w-home", foreground = "tail"),
                    PaneItem(pane = "w-home:p1", terminal = "pane:w-home:p1", tabId = "w-home:t1", workspaceId = "w-home", foreground = "-zsh"),
                    PaneItem(pane = "w-home:p3", terminal = "pane:w-home:p3", tabId = "w-home:t3", workspaceId = "w-home", agent = "claude", sessionId = "s-1"),
                    PaneItem(pane = "w-home:p4", terminal = "pane:w-home:p4", tabId = "w-home:t3", workspaceId = "w-home", agentSession = "s-old"),
                ) + extraPanes,
            ),
        ),
    )

    @Test fun homeSpaceFindsOnlyRoleHomeAndListsOnlyPlainShellsInTabOrder() {
        val listing = homeListing()
        val found = homeSpace(listing)
        assertNotNull(found)
        assertEquals("w-home", found!!.space.id)
        // Ordinary ~ workspace is untouched, and running/stopped Agents are excluded from the strip.
        assertEquals(listOf("pane:w-home:p1", "pane:w-home:p2"), found.shells.map { it.id })
        assertEquals(listOf("shell", "logs"), found.shells.map { it.label })
        assertEquals(listOf(1, 2), found.shells.map { it.number })
        // containsTerminal still recognizes an Agent running in the home space.
        assertTrue(found.containsTerminal("s-1"))
        assertFalse(found.containsTerminal("pane:w-ordinary:p1"))

        // An ordinary workspace named "~" or "Persona ~/" without role=="home" is NEVER matched.
        val ordinaryOnly = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    workspaces = listOf(PaneSpace("w1", "~"), PaneSpace("w2", "Persona ~/")),
                ),
            ),
        )
        assertNull(homeSpace(ordinaryOnly))
        // Fallback abilities for legacy nodes NEVER claim homeSpace = true.
        assertFalse(HostAbilities.fallback("herdr").homeSpace)
        assertFalse(HostAbilities.ALL.homeSpace)
        // Sessions in the home space cannot rename their space.
        val homeSession = Session(machineId = "m1", sessionId = "s1", spaceId = "w-home", spaceName = "Persona ~/", spaceRole = "home")
        assertFalse(homeSession.canRenameSpace(HostAbilities.ALL))
    }

    @Test fun homeUnavailableDistinguishesOutdatedOtherEngineAndNoEngine() {
        val ready = homeListing()
        assertNull(homeUnavailable(ready))

        val outdatedHerdr = PanesResponse(listOf(PaneHost(kind = "herdr", newTab = true, abilities = PaneAbilities(rename = true))))
        assertEquals(HomeUnavailable.NodeOutdated, homeUnavailable(outdatedHerdr))

        val otherEngine = PanesResponse(listOf(PaneHost(kind = "orca", newTab = true, abilities = PaneAbilities(rename = true))))
        assertEquals(HomeUnavailable.OtherEngine, homeUnavailable(otherEngine))

        val noEngine = PanesResponse(listOf(PaneHost(kind = "tern", newTab = false)))
        assertEquals(HomeUnavailable.NoEngine, homeUnavailable(noEngine))
    }

    @Test fun recencyTracksLastShellPerComputerAndKeepsComputerPlaceOnForget() {
        var rec = HomeTerminalRecency.EMPTY
        rec = rec.noteShown("m1", "pane:w1:p1")
        rec = rec.noteShown("m2", "pane:w2:p1")
        assertEquals(listOf("m2", "m1"), rec.order)
        assertEquals("pane:w2:p1", rec.pane["m2"])

        val roundTripped = HomeTerminalRecency.decode(HomeTerminalRecency.encode(rec))
        assertEquals(rec, roundTripped)

        // Forgetting a closed shell removes the pane id but keeps m2 first in order.
        val forgotten = rec.forgetShell("m2", "pane:w2:p1")
        assertEquals(listOf("m2", "m1"), forgotten.order)
        assertNull(forgotten.pane["m2"])
        assertEquals("pane:w1:p1", forgotten.pane["m1"])
    }

    @Test fun resolutionNeverSilentlySwitchesAwayFromOfflineOrOutdatedComputer() {
        val m1 = HomeTerminalComputer("m1", "Studio", online = false, supportsHomeSpace = true)
        val m2 = HomeTerminalComputer("m2", "Laptop", online = true, supportsHomeSpace = true)
        val rec = HomeTerminalRecency(order = listOf("m1"), pane = mapOf("m1" to "pane:w-home:p1"))
        val listings = mapOf("m2" to HomeTerminalListing(response = homeListing()))

        // Last used computer m1 is offline: report Offline(m1), NEVER jump to online m2!
        assertEquals(
            HomeTerminalResolution.Offline("m1"),
            resolveHomeTerminal(hubSupported = true, computers = listOf(m1, m2), recency = rec, listings = listings),
        )

        // Older hub -> HubOutdated
        assertEquals(
            HomeTerminalResolution.HubOutdated,
            resolveHomeTerminal(hubSupported = false, computers = listOf(m2), listings = listings),
        )

        // Multiple capable online computers without recency -> Pick
        val m1Online = m1.copy(online = true)
        val bothListings = mapOf(
            "m1" to HomeTerminalListing(response = homeListing()),
            "m2" to HomeTerminalListing(response = homeListing()),
        )
        val pick = resolveHomeTerminal(hubSupported = true, computers = listOf(m1Online, m2), listings = bothListings)
        assertTrue(pick is HomeTerminalResolution.Pick)
        assertEquals(listOf("m1", "m2"), (pick as HomeTerminalResolution.Pick).computers.map { it.id })

        // Closed last shell stays Closed (never Create) when marked gone.
        val singleShellListing = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(homeSpace = true),
                    workspaces = listOf(PaneSpace("w-home", "Persona ~/", role = "home")),
                    tabs = listOf(PaneTab("w-home:t1", "w-home", "shell", 1)),
                    panes = listOf(PaneItem("w-home:p1", "pane:w-home:p1", "w-home:t1", "w-home", foreground = "zsh")),
                ),
            ),
        )
        assertEquals(
            HomeTerminalResolution.Closed("m2"),
            resolveHomeTerminal(
                hubSupported = true,
                computers = listOf(m2),
                requestedMachineId = "m2",
                requestedTerminalId = "pane:w-home:p1",
                listings = mapOf("m2" to HomeTerminalListing(response = singleShellListing)),
                gone = setOf(homeTerminalKey("m2", "pane:w-home:p1")),
            ),
        )
    }

    @Test fun closeTabStopsDistinguishesPlainShellsFromRunningProgramsAndAgents() {
        val listing = homeListing(
            extraPanes = listOf(
                PaneItem("w-home:p5", "pane:w-home:p5", "w-home:t4", "w-home", foreground = null),
            ),
        )
        // t1 runs "-zsh" -> plain shell, closes directly without confirmation
        assertNull(closeTabStops(listing, "w-home:t1"))
        // t2 runs "tail" -> non-shell program, requires confirmation
        assertEquals(TabCloseStop.Program("tail"), closeTabStops(listing, "w-home:t2"))
        // t3 runs "claude" agent -> requires confirmation
        assertEquals(TabCloseStop.Agent("claude"), closeTabStops(listing, "w-home:t3"))
        // t4 has unknown foreground -> requires confirmation with empty name
        assertEquals(TabCloseStop.Program(""), closeTabStops(listing, "w-home:t4"))

        // Next shell selection prefers right neighbor, then left neighbor, then null.
        val shells = listOf(
            HomeShell("pane:1", "p1", "t1", 1, "one"),
            HomeShell("pane:2", "p2", "t2", 2, "two"),
            HomeShell("pane:3", "p3", "t3", 3, "three"),
        )
        assertEquals("pane:2", nextShellAfterTabClose(shells, "t1"))
        assertEquals("pane:3", nextShellAfterTabClose(shells, "t2"))
        assertEquals("pane:2", nextShellAfterTabClose(shells, "t3"))
        assertNull(nextShellAfterTabClose(listOf(shells[0]), "t1"))
    }

    @Test fun savedCommandsShowShellDefaultsUntilEditedAndAllowEmptyList() {
        assertEquals(SavedCommands.SHELL_DEFAULTS, SavedCommands.resolve(null))
        assertEquals(emptyList<String>(), SavedCommands.resolve(emptyList()))

        val added = SavedCommands.add(SavedCommands.SHELL_DEFAULTS, "  htop  ")!!
        assertEquals("htop", added.last())
        assertNull(SavedCommands.add(added, "   "))

        val updated = SavedCommands.update(added, 0, "ls -lah")!!
        assertEquals("ls -lah", updated[0])

        val removed = SavedCommands.remove(updated, 0)
        assertEquals(added.size - 1, removed.size)
    }

    @Test fun viewModelReusesLastShellOpensNewWithReuseFalseHandlesOutdatedAndNeverAutoOpensAfterClose() = runTest(mainDispatcher) {
        val openCalls = mutableListOf<Pair<String, Boolean>>()
        val closedTabs = mutableListOf<String>()
        val renamedTabs = mutableListOf<Pair<String, String>>()
        var failOutdated = false
        var currentResponse = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                    workspaces = listOf(PaneSpace("w-home", "Persona ~/", role = "home")),
                    tabs = listOf(PaneTab("w-home:t1", "w-home", "shell", 1)),
                    panes = listOf(PaneItem("w-home:p1", "pane:w-home:p1", "w-home:t1", "w-home", foreground = "zsh")),
                ),
            ),
        )
        val fakePanes = object : TerminalPanes {
            override val available = MutableStateFlow(true)
            override val homeSpaceAvailable = MutableStateFlow(true)
            override fun supportsHomeSpace(machineId: String) = true
            override suspend fun panes(machineId: String) = currentResponse
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
            override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?): NewPaneTab {
                openCalls += machineId to reuse
                if (failOutdated) {
                    throw object : RuntimeException("update node"), HubCodedFailure {
                        override val status: Int = 409
                        override val code: String = "node_outdated"
                    }
                }
                return if (reuse) NewPaneTab("w-home:p1", "pane:w-home:p1", "w-home:t1")
                else NewPaneTab("w-home:p2", "pane:w-home:p2", "w-home:t2")
            }

            override suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
                renamedTabs += tabId to label
            }

            override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
                closedTabs += tabId
                currentResponse = PanesResponse(
                    listOf(
                        PaneHost(
                            kind = "herdr",
                            newTab = true,
                            abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                            workspaces = listOf(PaneSpace("w-home", "Persona ~/", role = "home")),
                        ),
                    ),
                )
            }
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("m1", "Workstation", online = true)))
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val prefs = MemoryTerminalPreferences()
        val vm = HomeTerminalViewModel(fakePanes, sessions, prefs)

        vm.refresh()
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Create("m1"), vm.state.value.resolution)

        // Default auto-open passes reuse = true and saves recency locally
        vm.autoOpenIfNeeded("m1")
        advanceUntilIdle()
        assertEquals(listOf("m1" to true), openCalls)
        assertEquals(HomeTerminalResolution.Show("m1", "pane:w-home:p1"), vm.state.value.resolution)
        assertEquals("pane:w-home:p1", prefs.homeRecency.pane["m1"])

        // Rename tab forwards to panes.renameTab
        vm.renameTab("m1", "w-home:t1", "build logs", "herdr")
        advanceUntilIdle()
        assertEquals(listOf("w-home:t1" to "build logs"), renamedTabs)

        // "+" passes reuse = false and handles 409 node_outdated cleanly
        failOutdated = true
        vm.openShell("m1", reuse = false, atTerminal = "pane:w-home:p1")
        advanceUntilIdle()
        assertEquals(listOf("m1" to true, "m1" to false), openCalls)
        assertEquals(HomeShellFailureKind.NodeOutdated, vm.state.value.openFailure?.kind)
        failOutdated = false

        // Closing the sole tab transitions to Closed and NEVER calls openHomeShell again!
        val beforeCloseOpens = openCalls.size
        val soleShell = vm.state.value.shells.single()
        vm.closeTab("m1", soleShell, "herdr")
        advanceUntilIdle()
        assertEquals(listOf("w-home:t1"), closedTabs)
        assertEquals(HomeTerminalResolution.Closed("m1"), vm.state.value.resolution)
        assertEquals(beforeCloseOpens, openCalls.size)
        assertNull(prefs.homeRecency.pane["m1"])

        // Saved commands mutate locally and persist to preferences
        vm.addSavedCommand("docker ps")
        advanceUntilIdle()
        assertTrue("docker ps" in vm.state.value.savedCommands)
        assertEquals(vm.state.value.savedCommands, prefs.savedCommands)
        vm.removeSavedCommand(vm.state.value.savedCommands.lastIndex)
        advanceUntilIdle()
        assertFalse("docker ps" in vm.state.value.savedCommands)
    }

    @Test fun openShellDoesNotHijackFocusRecencyOrFailureAfterSwitchingComputers() = runTest(mainDispatcher) {
        val openGateA1 = CompletableDeferred<NewPaneTab>()
        val openGateA2 = CompletableDeferred<NewPaneTab>()
        val openGateB = CompletableDeferred<NewPaneTab>()
        var openCallsA = 0
        var panesReadsA = 0
        val listingA = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                    workspaces = listOf(PaneSpace("w-a", "Persona ~/", role = "home")),
                    tabs = listOf(PaneTab("w-a:t1", "w-a", "shell-a", 1)),
                    panes = listOf(PaneItem("w-a:p1", "pane:w-a:p1", "w-a:t1", "w-a", foreground = "zsh")),
                ),
            ),
        )
        val listingB = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                    workspaces = listOf(PaneSpace("w-b", "Persona ~/", role = "home")),
                    tabs = listOf(PaneTab("w-b:t1", "w-b", "shell-b", 1)),
                    panes = listOf(PaneItem("w-b:p1", "pane:w-b:p1", "w-b:t1", "w-b", foreground = "zsh")),
                ),
            ),
        )
        val fakePanes = object : TerminalPanes {
            override val available = MutableStateFlow(true)
            override val homeSpaceAvailable = MutableStateFlow(true)
            override fun supportsHomeSpace(machineId: String) = true
            override suspend fun panes(machineId: String): PanesResponse {
                if (machineId == "mA") {
                    panesReadsA += 1
                    return listingA
                }
                return listingB
            }

            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
            override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?): NewPaneTab {
                return if (machineId == "mA") {
                    openCallsA += 1
                    if (openCallsA == 1) openGateA1.await() else openGateA2.await()
                } else {
                    openGateB.await()
                }
            }
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(
                listOf(
                    Machine("mA", "Studio", online = true),
                    Machine("mB", "Laptop", online = true),
                ),
            )
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val prefs = MemoryTerminalPreferences()
        val vm = HomeTerminalViewModel(fakePanes, sessions, prefs, initialMachineId = "mA")

        vm.refresh()
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Create("mA"), vm.state.value.resolution)

        // Start opening mA, then switch to mB while mA is still in-flight.
        vm.autoOpenIfNeeded("mA")
        runCurrent()
        assertTrue("mA" in vm.state.value.openingMachineIds)

        vm.selectComputer("mB")
        advanceUntilIdle()
        assertEquals("mB", vm.state.value.currentMachineId)
        assertFalse(vm.state.value.isOpeningCurrent)

        // Concurrent openShell on mB must NOT be blocked by in-flight mA.
        vm.openShell("mB", reuse = true, atTerminal = null)
        runCurrent()
        assertEquals(setOf("mA", "mB"), vm.state.value.openingMachineIds)

        openGateB.complete(NewPaneTab("w-b:p1", "pane:w-b:p1", "w-b:t1"))
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Show("mB", "pane:w-b:p1"), vm.state.value.resolution)
        assertEquals(listOf("mB"), prefs.homeRecency.order)

        // Stale mA completes successfully: refreshes mA listing, but NEVER hijacks focus or recency from mB!
        val readsBeforeComplete = panesReadsA
        openGateA1.complete(NewPaneTab("w-a:p1", "pane:w-a:p1", "w-a:t1"))
        advanceUntilIdle()
        assertTrue(panesReadsA > readsBeforeComplete)
        assertEquals(HomeTerminalResolution.Show("mB", "pane:w-b:p1"), vm.state.value.resolution)
        assertEquals(listOf("mB"), prefs.homeRecency.order)
        assertNull(prefs.homeRecency.pane["mA"])
        assertTrue(vm.state.value.openingMachineIds.isEmpty())

        // Stale mA fails after switching to mB: NEVER overwrites openFailure on mB!
        vm.selectComputer("mA")
        advanceUntilIdle()
        vm.openShell("mA", reuse = false, atTerminal = null)
        runCurrent()
        vm.selectComputer("mB")
        advanceUntilIdle()
        openGateA2.completeExceptionally(
            object : RuntimeException("update node"), HubCodedFailure {
                override val status: Int = 409
                override val code: String = "node_outdated"
            },
        )
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Show("mB", "pane:w-b:p1"), vm.state.value.resolution)
        assertNull(vm.state.value.openFailure)
        assertTrue(vm.state.value.openingMachineIds.isEmpty())
    }

    @Test fun closeTabDoesNotJumpFocusBackAfterSwitchingComputers() = runTest(mainDispatcher) {
        val closeGateA = CompletableDeferred<Unit>()
        var listingA = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                    workspaces = listOf(PaneSpace("w-a", "Persona ~/", role = "home")),
                    tabs = listOf(PaneTab("w-a:t1", "w-a", "shell-a", 1)),
                    panes = listOf(PaneItem("w-a:p1", "pane:w-a:p1", "w-a:t1", "w-a", foreground = "zsh")),
                ),
            ),
        )
        val listingB = PanesResponse(
            listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                    workspaces = listOf(PaneSpace("w-b", "Persona ~/", role = "home")),
                    tabs = listOf(PaneTab("w-b:t1", "w-b", "shell-b", 1)),
                    panes = listOf(PaneItem("w-b:p1", "pane:w-b:p1", "w-b:t1", "w-b", foreground = "zsh")),
                ),
            ),
        )
        val fakePanes = object : TerminalPanes {
            override val available = MutableStateFlow(true)
            override val homeSpaceAvailable = MutableStateFlow(true)
            override fun supportsHomeSpace(machineId: String) = true
            override suspend fun panes(machineId: String) = if (machineId == "mA") listingA else listingB
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
            override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
                closeGateA.await()
                listingA = PanesResponse(
                    listOf(
                        PaneHost(
                            kind = "herdr",
                            newTab = true,
                            abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = true),
                            workspaces = listOf(PaneSpace("w-a", "Persona ~/", role = "home")),
                        ),
                    ),
                )
            }
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(
                listOf(
                    Machine("mA", "Studio", online = true),
                    Machine("mB", "Laptop", online = true),
                ),
            )
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val prefs = MemoryTerminalPreferences(
            homeRecency = HomeTerminalRecency(
                order = listOf("mA", "mB"),
                pane = mapOf("mA" to "pane:w-a:p1", "mB" to "pane:w-b:p1"),
            ),
        )
        val vm = HomeTerminalViewModel(fakePanes, sessions, prefs)

        vm.refresh()
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Show("mA", "pane:w-a:p1"), vm.state.value.resolution)

        // Start closing mA's tab, then switch to mB before closeTab returns.
        val shellA = vm.state.value.shells.single()
        vm.closeTab("mA", shellA, "herdr")
        runCurrent()

        vm.selectComputer("mB")
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Show("mB", "pane:w-b:p1"), vm.state.value.resolution)

        // Complete closeTab(mA): forgets mA's closed shell and refreshes mA, but NEVER jumps focus back to mA!
        closeGateA.complete(Unit)
        advanceUntilIdle()
        assertEquals(HomeTerminalResolution.Show("mB", "pane:w-b:p1"), vm.state.value.resolution)
        assertNull(prefs.homeRecency.pane["mA"])
        assertEquals("pane:w-b:p1", prefs.homeRecency.pane["mB"])
        assertTrue(homeShells(vm.state.value.listings["mA"]?.response).isEmpty())
    }
}
