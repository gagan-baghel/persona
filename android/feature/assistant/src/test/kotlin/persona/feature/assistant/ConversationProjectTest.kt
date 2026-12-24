package persona.feature.assistant

import androidx.activity.ComponentActivity
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.HubScope
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ConversationProject
import persona.core.contracts.api.ConversationProjectSuggestion
import persona.core.contracts.api.DraftSnapshot
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.MainConversationSender
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.util.Locale

/**
 * Unit and Compose UI tests for Android conversation-project binding (#31854, aligned with Web #31895).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class ConversationProjectTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val mainKey = SessionKey("mac", "main")
    private val sideKey = SessionKey("mac", "side-1")
    private val bgKey = SessionKey("mac", "bg-supervisor")
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    @Before fun setup() = AssistantManagerChoice.choose("hub", null, "assistant")
    @After fun cleanup() = AssistantManagerChoice.reset()

    // ------------------------------------------------------------------ pure choice & gating logic

    @Test fun knowledgeProjectsFiltersIgnoredEntriesAndFallsBackToSlug() {
        val entries = listOf(
            KnowledgeEntry("projects", "weather", "Weather app", extra = "long · active"),
            KnowledgeEntry("projects", "junk", "Ignored item", extra = "short · ignored"),
            KnowledgeEntry("projects", "unnamed", "", extra = "short · active"),
            KnowledgeEntry("projects", " ", "Blank id", extra = "short · active"),
        )
        assertEquals(
            listOf(
                ConversationProjectChoice("weather", "Weather app"),
                ConversationProjectChoice("unnamed", "unnamed"),
            ),
            knowledgeProjectsOf(entries),
        )
    }

    @Test fun conversationProjectChoicesOrdersBoundThenSuggestionsThenSortedRestAndDeduplicates() {
        val list = listOf(
            ConversationProjectChoice("weather", "Weather app"),
            ConversationProjectChoice("release", "Release train"),
            ConversationProjectChoice("garden", "Garden"),
        )
        val suggestedView = ConversationProject(
            conversationId = "c",
            project = "",
            suggestions = listOf(
                ConversationProjectSuggestion("release", "Release train"),
                ConversationProjectSuggestion("weather", "Weather app"),
                ConversationProjectSuggestion("release", "Duplicate"),
            ),
        )
        val suggestedChoices = conversationProjectChoices(suggestedView, list, locale = Locale.US)
        assertEquals(listOf("release", "weather", "garden"), suggestedChoices.map { it.slug })
        assertEquals(listOf(true, true, false), suggestedChoices.map { it.suggested })
        assertEquals(listOf(false, false, false), suggestedChoices.map { it.current })

        // Bound project stays first even when missing from KB list.
        val boundView = ConversationProject(conversationId = "c", project = "old-area", name = "Old area")
        val boundChoices = conversationProjectChoices(boundView, list, locale = Locale.US)
        assertEquals(
            listOf("old-area" to "Old area", "garden" to "Garden", "release" to "Release train", "weather" to "Weather app"),
            boundChoices.map { it.slug to it.name },
        )
        assertTrue(boundChoices.first().current)
        assertFalse(boundChoices.first().suggested)

        // Case-insensitive search filters by both display name and slug.
        assertEquals(listOf("weather"), conversationProjectChoices(suggestedView, list, query = "WEATHER", locale = Locale.US).map { it.slug })
        assertEquals(listOf("old-area"), conversationProjectChoices(boundView, list, query = "old-a", locale = Locale.US).map { it.slug })
        assertTrue(conversationProjectChoices(boundView, list, query = "nonexistent", locale = Locale.US).isEmpty())
        assertTrue(conversationProjectChoices(null, emptyList(), locale = Locale.US).isEmpty())
    }

    @Test fun conversationProjectAllowedOnlyForNonMainNonBackgroundAssistantChats() {
        val ordinary = Session(machineId = "mac", sessionId = "side-1", title = "Trip plan", assistant = true)
        val main = Session(machineId = "mac", sessionId = "main", title = "Main", assistant = true)
        val background = Session(machineId = "mac", sessionId = "bg-supervisor", title = "Supervisor", assistant = true)
        val agent = Session(machineId = "mac", sessionId = "agent-1", title = "Repo", assistant = false)
        val deleted = ordinary.copy(deleted = true)

        assertTrue(conversationProjectAllowed(ordinary, available = true, main = mainKey, backgroundSupervisor = bgKey.sessionId))
        assertFalse(conversationProjectAllowed(ordinary, available = false, main = mainKey, backgroundSupervisor = bgKey.sessionId))
        assertFalse(conversationProjectAllowed(null, available = true, main = mainKey, backgroundSupervisor = bgKey.sessionId))
        assertFalse(conversationProjectAllowed(main, available = true, main = mainKey, backgroundSupervisor = bgKey.sessionId))
        assertFalse(conversationProjectAllowed(background, available = true, main = mainKey, backgroundSupervisor = bgKey.sessionId))
        assertFalse(conversationProjectAllowed(agent, available = true, main = mainKey, backgroundSupervisor = bgKey.sessionId))
        assertFalse(conversationProjectAllowed(deleted, available = true, main = mainKey, backgroundSupervisor = bgKey.sessionId))
    }

    // ------------------------------------------------------------------ Compose UI tests

    private class FakeManagement(
        var getHandler: suspend (SessionKey) -> ConversationProject? = { ConversationProject(conversationId = it.sessionId) },
        var setHandler: suspend (SessionKey, String) -> ConversationProject = { session, project ->
            ConversationProject(conversationId = session.sessionId, project = project, name = project)
        },
        var notesGetHandler: suspend (String) -> persona.core.contracts.api.DirectionLeader? = { null },
        var notesSetHandler: suspend (String, String, String?) -> persona.core.contracts.api.DirectionNotesResult = { _, notes, _ ->
            persona.core.contracts.api.DirectionNotesResult(notes = notes.trim(), notesAt = "2026-12-25T01:00:00Z")
        },
    ) : AssistantManagement {
        val puts = mutableListOf<Pair<SessionKey, String>>()
        val notePuts = mutableListOf<Triple<String, String, String?>>()
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun conversationProject(session: SessionKey): ConversationProject? = getHandler(session)
        override suspend fun setConversationProject(session: SessionKey, project: String): ConversationProject {
            puts += session to project
            return setHandler(session, project)
        }
        override suspend fun directionNotes(id: String) = notesGetHandler(id)
        override suspend fun updateDirectionNotes(id: String, notes: String, notesAt: String?): persona.core.contracts.api.DirectionNotesResult {
            notePuts += Triple(id, notes, notesAt)
            return notesSetHandler(id, notes, notesAt)
        }
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = error("unused")
        override suspend fun freshTask(id: String): ScheduledTask = error("unused")
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes() = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }

    private class FakeKnowledge(
        private val handler: suspend () -> List<KnowledgeEntry>,
    ) : KnowledgeRepository {
        override val scope = HubScope("hub", "gen")
        override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList =
            if (kind == KnowledgeKind.Projects) KnowledgeList(handler()) else KnowledgeList()
        override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
        override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
    }

    @Test fun dialogShowsLoadingThenSuggestionsAndBindsOnTap() {
        val gate = CompletableDeferred<ConversationProject>()
        val management = FakeManagement(
            getHandler = { gate.await() },
            setHandler = { session, project ->
                ConversationProject(session.sessionId, "mac", project, "Release train")
            },
        )
        val kb = FakeKnowledge {
            listOf(
                KnowledgeEntry("projects", "garden", "Garden"),
                KnowledgeEntry("projects", "release", "Release train"),
            )
        }
        val saved = mutableListOf<Pair<ConversationProject, String>>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ConversationProjectDialog(
                    session = sideKey,
                    management = management,
                    knowledge = kb,
                    onDismiss = {},
                    onSaved = { view, notice -> saved += view to notice },
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-project-loading").assertIsDisplayed()

        gate.complete(
            ConversationProject(
                conversationId = sideKey.sessionId,
                project = "",
                suggestions = listOf(ConversationProjectSuggestion("release", "Release train")),
            ),
        )
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-choices").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Release train").assertIsDisplayed()
        rule.onNodeWithText("Suggested").assertIsDisplayed()
        rule.onNodeWithText("Garden").assertIsDisplayed()
        rule.onAllNodesWithTag("conversation-project-remove").assertCountEquals(0)

        val releaseTop = rule.onNodeWithTag("conversation-project-choice-release").fetchSemanticsNode().boundsInRoot.top
        val gardenTop = rule.onNodeWithTag("conversation-project-choice-garden").fetchSemanticsNode().boundsInRoot.top
        assertTrue("Suggested project should appear before non-suggested projects", releaseTop < gardenTop)

        rule.onNodeWithTag("conversation-project-choice-release").performClick()
        rule.waitUntil(5_000) { saved.isNotEmpty() }
        assertEquals(listOf(sideKey to "release"), management.puts)
        assertEquals("Moved to Release train", saved.single().second)
    }

    @Test fun dialogShowsCurrentBadgeAndRemovesBoundProject() {
        val management = FakeManagement(
            getHandler = {
                ConversationProject(sideKey.sessionId, "mac", "old-area", "Old area")
            },
            setHandler = { session, project ->
                ConversationProject(session.sessionId, "mac", project, "")
            },
        )
        // KB fails to load — bound project must still render without crashing.
        val failingKb = FakeKnowledge { throw IllegalStateException("kb offline") }
        val saved = mutableListOf<String>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ConversationProjectDialog(
                    session = sideKey,
                    management = management,
                    knowledge = failingKb,
                    onDismiss = {},
                    onSaved = { _, notice -> saved += notice },
                )
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-choice-old-area").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("conversation-project-choice-old-area").assertIsSelected().assertIsNotEnabled()
        rule.onNodeWithText("Current").assertIsDisplayed()
        rule.onNodeWithTag("conversation-project-remove").assertIsDisplayed().assertIsEnabled().performClick()
        rule.waitUntil(5_000) { saved.isNotEmpty() }
        assertEquals(listOf(sideKey to ""), management.puts)
        assertEquals(listOf("Removed from its project"), saved)
    }

    @Test fun dialogFiltersBySearchShowsEmptyStateAndPreservesServerSaveError() {
        val management = FakeManagement(
            getHandler = { ConversationProject(sideKey.sessionId, project = "") },
            setHandler = { _, _ ->
                throw HubFailure(HubError.Server, "no knowledge-base project \"garden\"", status = 400)
            },
        )
        val kb = FakeKnowledge {
            listOf(
                KnowledgeEntry("projects", "garden", "Garden"),
                KnowledgeEntry("projects", "release", "Release train"),
            )
        }
        var dismissed = false
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ConversationProjectDialog(
                    session = sideKey,
                    management = management,
                    knowledge = kb,
                    onDismiss = { dismissed = true },
                    onSaved = { _, _ -> },
                )
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-choice-garden").fetchSemanticsNodes().isNotEmpty() }

        // Save error keeps dialog open and displays the server message.
        rule.onNodeWithTag("conversation-project-choice-garden").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-save-error").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("no knowledge-base project \"garden\"").assertIsDisplayed()
        assertFalse(dismissed)

        // Search filtering matches by display name and slug, and shows empty state when no project matches.
        val searchField = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("conversation-project-search")))
        searchField.performTextInput("train")
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-project-choice-release").assertIsDisplayed()
        rule.onAllNodesWithTag("conversation-project-choice-garden").assertCountEquals(0)

        searchField.performTextReplacement("zzz-no-match")
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-project-empty").assertIsDisplayed()
        rule.onNodeWithText("No projects found").assertIsDisplayed()
    }

    @Test fun dialogDisablesDuplicateClicksWhileSaving() {
        val saveGate = CompletableDeferred<ConversationProject>()
        val management = FakeManagement(
            getHandler = { ConversationProject(sideKey.sessionId, project = "") },
            setHandler = { _, _ -> saveGate.await() },
        )
        val kb = FakeKnowledge {
            listOf(
                KnowledgeEntry("projects", "garden", "Garden"),
                KnowledgeEntry("projects", "release", "Release train"),
            )
        }
        val saved = mutableListOf<String>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ConversationProjectDialog(
                    session = sideKey,
                    management = management,
                    knowledge = kb,
                    onDismiss = {},
                    onSaved = { _, notice -> saved += notice },
                )
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-choice-garden").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("conversation-project-choice-garden").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-project-choice-release").assertIsNotEnabled()
        assertEquals(listOf(sideKey to "garden"), management.puts)

        saveGate.complete(ConversationProject(sideKey.sessionId, "mac", "garden", "Garden"))
        rule.waitUntil(5_000) { saved.isNotEmpty() }
        assertEquals(listOf("Moved to Garden"), saved)
    }

    @Test fun dialogDegradesGracefullyOnOlderHubWithoutRoute() {
        val management = FakeManagement(getHandler = { null })
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ConversationProjectDialog(
                    session = sideKey,
                    management = management,
                    knowledge = null,
                    onDismiss = {},
                    onSaved = { _, _ -> },
                )
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-unsupported").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("This Persona server does not support conversation projects yet.").assertIsDisplayed()
    }

    @Test fun rapidSessionSwitchDiscardsStaleSessionResponse() {
        val sessionA = SessionKey("mac", "conv-a")
        val sessionB = SessionKey("mac", "conv-b")
        val gateA = CompletableDeferred<ConversationProject>()
        val management = FakeManagement(
            getHandler = { session ->
                if (session == sessionA) gateA.await()
                else ConversationProject(sessionB.sessionId, "mac", "project-b", "Project B")
            },
        )
        var active by mutableStateOf(sessionA)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ConversationProjectDialog(
                    session = active,
                    management = management,
                    knowledge = null,
                    onDismiss = {},
                    onSaved = { _, _ -> },
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("conversation-project-loading").assertIsDisplayed()

        // Switch quickly to session B before session A resolves.
        active = sessionB
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-choice-project-b").fetchSemanticsNodes().isNotEmpty() }

        // Even if session A's deferred completes later, session B's state stays intact.
        gateA.complete(ConversationProject(sessionA.sessionId, "mac", "project-a", "Project A"))
        rule.waitForIdle()
        rule.onNodeWithText("Project B").assertIsDisplayed()
        rule.onAllNodesWithText("Project A").assertCountEquals(0)
    }

    private inner class FakeAssistantHub(snapshot: AssistantSnapshot) : AssistantRepository, MessageSender, MainConversationSender {
        override val assistant = MutableStateFlow(snapshot)
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun refresh() = Unit
        override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        suspend fun start() = SessionKey("mac", "new")
    }

    @Test fun assistantScreenMenuGatesProjectItemToOrdinaryConversationsAndOpensDialog() {
        val snapshot = AssistantSnapshot(
            mainSession = mainKey,
            backgroundSupervisor = bgKey.sessionId,
            conversations = listOf(
                Session(machineId = "mac", sessionId = "main", title = "Main", assistant = true),
                Session(machineId = "mac", sessionId = "side-1", title = "Trip plan", assistant = true),
                Session(machineId = "mac", sessionId = "bg-supervisor", title = "Background", assistant = true),
            ),
        )
        val hub = FakeAssistantHub(snapshot)
        val management = FakeManagement(
            getHandler = {
                ConversationProject(
                    conversationId = it.sessionId,
                    project = "",
                    suggestions = listOf(ConversationProjectSuggestion("trip", "Japan trip")),
                )
            },
        )
        val knowledgeConnection = object : KnowledgeConnection {
            override val current = MutableStateFlow<KnowledgeRepository?>(
                FakeKnowledge { listOf(KnowledgeEntry("projects", "trip", "Japan trip")) },
            )
        }
        var target by mutableStateOf(mainKey)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalManagerRoster provides ManagerRoster(listOf(
                    HubManager("assistant", "Helper", online = true, isDefault = true),
                ), "assistant")) {
                    AssistantScreen(
                        navigator = navigator,
                        repository = hub,
                        messageSender = hub,
                        startConversation = hub::start,
                        management = management,
                        knowledge = knowledgeConnection,
                        mainConversationSender = hub,
                        requestedSession = target,
                        connection = ConnectionState.Online,
                        machines = listOf(Machine("mac", name = "MacBook", online = true)),
                        chatContent = { Text("chat:${it.sessionId}") },
                    )
                }
            }
        }
        rule.waitForIdle()

        // 1. Main conversation: Project & notes… must NOT appear.
        rule.onNodeWithText("Persona").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Project & notes…").assertCountEquals(0)
        rule.onNodeWithText("Details").performClick()
        rule.waitForIdle()
        rule.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        rule.waitForIdle()

        // 2. Background supervisor conversation: Project & notes… must NOT appear.
        target = bgKey
        rule.waitForIdle()
        rule.onNodeWithText("Persona").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Project & notes…").assertCountEquals(0)
        rule.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        rule.waitForIdle()

        // 3. Ordinary non-main conversation: Project & notes… appears and opens ConversationProjectDialog with notes editor.
        target = sideKey
        rule.waitForIdle()
        rule.onNodeWithText("Persona").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Project & notes…").assertIsDisplayed().performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-sheet").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Japan trip").assertIsDisplayed()
        rule.onNodeWithText("Suggested").assertIsDisplayed()
        rule.onNodeWithTag("conversation-notes-field").assertExists()
    }

    @Test fun dialogPreservesUnsavedNotesAcrossProjectSaveAndReopenUntilSaved() {
        ConversationNotesDraftStore.clear()
        try {
            var serverNotes = "Existing rule"
            val management = FakeManagement(
                getHandler = {
                    ConversationProject(
                        conversationId = it.sessionId,
                        project = "",
                        suggestions = listOf(ConversationProjectSuggestion("release", "Release train")),
                    )
                },
                setHandler = { session, project ->
                    ConversationProject(session.sessionId, "mac", project, if (project.isEmpty()) "" else "Release train")
                },
                notesGetHandler = {
                    persona.core.contracts.api.DirectionLeader(
                        id = it,
                        notes = serverNotes,
                        notesAt = "2026-12-25T00:00:00Z",
                    )
                },
                notesSetHandler = { _, notes, _ ->
                    serverNotes = notes.trim()
                    persona.core.contracts.api.DirectionNotesResult(notes = serverNotes, notesAt = "2026-12-25T01:00:00Z")
                },
            )
            val kb = FakeKnowledge {
                listOf(KnowledgeEntry("projects", "release", "Release train"))
            }
            var open by mutableStateOf(true)
            var savedCloseCalls = 0
            val notices = mutableListOf<String>()
            val notesSavedNotices = mutableListOf<String>()

            rule.setContent {
                PersonaTheme(reduceMotion = true) {
                    if (open) {
                        ConversationProjectDialog(
                            session = sideKey,
                            management = management,
                            knowledge = kb,
                            onDismiss = { open = false },
                            onSaved = { _, notice ->
                                savedCloseCalls++
                                notices += notice
                                open = false
                            },
                            onNotesSaved = { notices += it; notesSavedNotices += it },
                            onProjectNotice = { notices += it },
                        )
                    }
                }
            }
            rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-choice-release").fetchSemanticsNodes().isNotEmpty() }
            rule.waitUntil(5_000) { rule.onAllNodesWithText("Existing rule").fetchSemanticsNodes().isNotEmpty() }

            // Edit standing notes without saving, then bind a project: sheet stays open and keeps the unsaved draft.
            val notesField = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("conversation-notes-field")))
            notesField.performTextReplacement("Existing rule + unsaved draft")
            rule.waitForIdle()
            rule.onNodeWithTag("conversation-project-choice-release").performClick()
            rule.waitUntil(5_000) { management.puts == listOf(sideKey to "release") }
            rule.waitForIdle()
            assertEquals("Binding a project with unsaved notes must not close the sheet", 0, savedCloseCalls)
            assertTrue(open)
            assertEquals(listOf("Moved to Release train"), notices)
            rule.onNodeWithText("Existing rule + unsaved draft").assertExists()

            // Dismissing and reopening the sheet restores the unsaved draft for this conversation.
            rule.runOnIdle { open = false }
            rule.waitForIdle()
            rule.runOnIdle { open = true }
            rule.waitUntil(5_000) { rule.onAllNodesWithTag("conversation-project-sheet").fetchSemanticsNodes().isNotEmpty() }
            rule.waitUntil(5_000) { rule.onAllNodesWithText("Existing rule + unsaved draft").fetchSemanticsNodes().isNotEmpty() }

            // Saving notes clears the cached draft so future reopens reflect authoritative server notes.
            rule.onNodeWithTag("conversation-notes-save").performClick()
            rule.waitUntil(5_000) { notesSavedNotices.isNotEmpty() }
            assertEquals(listOf(Triple(sideKey.sessionId, "Existing rule + unsaved draft", "2026-12-25T00:00:00Z")), management.notePuts)
            assertNull(ConversationNotesDraftStore.get(sideKey.sessionId))

            serverNotes = "Updated remotely"
            rule.runOnIdle { open = false }
            rule.waitForIdle()
            rule.runOnIdle { open = true }
            rule.waitUntil(5_000) { rule.onAllNodesWithText("Updated remotely").fetchSemanticsNodes().isNotEmpty() }
        } finally {
            ConversationNotesDraftStore.clear()
        }
    }
}
