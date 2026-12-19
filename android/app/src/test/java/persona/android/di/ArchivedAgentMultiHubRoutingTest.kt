package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.android.ui.filterMergedAgentSearchResult
import persona.android.ui.resolveHubRoute
import persona.core.contracts.ArchiveSource
import persona.core.contracts.GroupKeys
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentArchives
import persona.core.contracts.api.AgentSearchResult
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubGroupInfo
import persona.core.contracts.api.HubMemberInfo
import persona.core.navigation.AppTab
import persona.core.navigation.ChatRoute
import persona.core.navigation.MessageJumps

class ArchivedAgentMultiHubRoutingTest {
    @Test fun chatActionsInGroupStripsAndRestoresSuffixForIncludeArchivedCompleteRow() = runBlocking {
        val names = GroupNames("g1a2b3c4d")
        var seenMachine: String? = null
        var seenIncludeArchived: Boolean? = null
        val raw = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun completeRow(session: Session, includeArchived: Boolean): Session? {
                seenMachine = session.machineId
                seenIncludeArchived = includeArchived
                return Session(
                    machineId = session.machineId,
                    sessionId = session.sessionId,
                    title = "Archived work session",
                    archived = true,
                    archiveSource = ArchiveSource(kind = "user", client = "web"),
                )
            }
        }
        val grouped = raw.inGroup(names)
        val suffixedMachine = GroupKeys.machine("mac-1", "g1a2b3c4d")
        val resolved = grouped.completeRow(Session(suffixedMachine, "arch-9"), includeArchived = true)
        assertEquals("mac-1", seenMachine)
        assertEquals(true, seenIncludeArchived)
        assertEquals(suffixedMachine, resolved?.machineId)
        assertTrue(resolved?.isArchivedAgent == true)
        assertEquals("user", resolved?.archiveSource?.kind)
    }

    @Test fun mergedAgentArchivesRoutesMachineScopedListWithRawMachineId() = runBlocking {
        val primaryNames = GroupNames(null)
        val secondaryNames = GroupNames("g1a2b3c4d")
        var primaryCalled = false
        var secondarySeenMachine: String? = null
        val primary = object : AgentArchives {
            override val supported = true
            override suspend fun list() = emptyList<Session>()
            override suspend fun list(machineId: String?): List<Session> {
                primaryCalled = true
                return emptyList()
            }
            override suspend fun archive(key: SessionKey) = Unit
            override suspend fun restore(key: SessionKey) = Unit
        }
        val secondary = object : AgentArchives {
            override val supported = true
            override suspend fun list() = list(null)
            override suspend fun list(machineId: String?): List<Session> {
                secondarySeenMachine = machineId
                return listOf(Session(machineId ?: "mac-w", "arch1234-full", archived = true))
            }
            override suspend fun archive(key: SessionKey) = Unit
            override suspend fun restore(key: SessionKey) = Unit
        }.inGroup(secondaryNames)

        val merged = mergedAgentArchives(listOf(primaryNames, secondaryNames), listOf(primary, secondary))
        val targetMachine = GroupKeys.machine("mac-w", "g1a2b3c4d")
        val hits = merged.list(targetMachine)
        assertEquals(false, primaryCalled)
        assertEquals("mac-w", secondarySeenMachine)
        assertEquals(listOf(SessionKey(targetMachine, "arch1234-full")), hits.map { it.key })
    }

    @Test fun coldStartArchivedDeepLinkRoutesAndPreservesItemJumpForShortId() {
        val groups = listOf(
            HubGroupInfo(
                id = "g-work",
                name = "Work",
                namespace = "g1a2b3c4d",
                selected = true,
                state = ConnectionState.Online,
                hubs = listOf(HubMemberInfo("hub-w", "Work", paired = true, connected = true)),
            ),
        )
        val route = resolveHubRoute(
            link = "https://hub.example/s/mac-w/arch1234?at=item-42",
            hubs = listOf("https://hub.example"),
            namespace = "g1a2b3c4d",
            sessions = emptyList(),
            assistant = AssistantSnapshot(),
            groups = groups,
        )
        val chat = route?.key as? ChatRoute
        val expectedMachine = GroupKeys.machine("mac-w", "g1a2b3c4d")
        assertEquals(AppTab.Agents, route?.tab)
        assertEquals(expectedMachine, chat?.machineId)
        assertEquals("arch1234", chat?.sessionId)
        // Retargeting after archived prefix lookup moves the jump to the full session ID.
        MessageJumps.retarget(expectedMachine, "arch1234", "arch1234-full-uuid")
        assertEquals("item-42", MessageJumps.take(expectedMachine, "arch1234-full-uuid"))
    }

    @Test fun filterMergedAgentSearchResultDropsForeignAssistantAndHiddenBotmuxAndKeepsCoverage() {
        val secondaryMachine = GroupKeys.machine("mac-w", "g1a2b3c4d")
        val ownActive = Session("mac-1", "live-1", title = "Own active", manager = "mgr-a")
        val ownArchived = Session("mac-1", "arch-1", title = "Own archived", manager = "mgr-a", archived = true)
        val foreignArchived = Session("mac-1", "arch-foreign", title = "Other assistant", manager = "mgr-b", archived = true)
        val assistantChat = Session("mac-1", "conv-1", title = "Persona chat", manager = "mgr-a", assistant = true)
        val hiddenPrimaryBotmux = Session("mac-1", "bot-1", title = "Hidden botmux", manager = "mgr-a", paneId = "botmux:room-1", archived = true)
        val visibleSecondaryBotmux = Session(secondaryMachine, "bot-2", title = "Visible work botmux", paneId = "botmux:room-2", archived = true)

        val assistant = CurrentAssistant(
            choice = AssistantManagerChoice.Choice(manager = "mgr-a", defaultId = "default"),
            group = null,
        )
        val filtered = filterMergedAgentSearchResult(
            result = AgentSearchResult(
                sessions = listOf(
                    ownActive,
                    ownArchived,
                    foreignArchived,
                    assistantChat,
                    hiddenPrimaryBotmux,
                    visibleSecondaryBotmux,
                ),
                coveredNamespaces = setOf(null, "g1a2b3c4d"),
            ),
            assistant = assistant,
            hiddenBotmuxHubs = setOf(null),
        )
        assertEquals(
            listOf(ownActive.key, ownArchived.key, visibleSecondaryBotmux.key),
            filtered.sessions.map { it.key },
        )
        assertEquals(setOf(null, "g1a2b3c4d"), filtered.coveredNamespaces)
    }
}
