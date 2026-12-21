package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.AgentCommunicationScope
import persona.core.contracts.Machine
import persona.core.contracts.MessageAuthorization
import persona.core.contracts.Session
import persona.core.contracts.SessionInfo
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.StandingAuthorizationList
import persona.core.contracts.Subagent
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.designsystem.AppStyle
import persona.core.designsystem.InWindowLayerHost
import persona.core.designsystem.InWindowLayers
import persona.core.designsystem.LocalInWindowLayers
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class SessionOverviewCommunicationGrantsUiTest {
    @get:Rule
    val rule = createComposeRule()

    private fun grant(
        id: String,
        machineId: String,
        sessionId: String,
        topic: String,
        todoId: String? = "todo-release-42",
        recipients: List<String> = listOf("oc_qa_group", "ou_release_lead"),
        identity: String = "bot",
    ) = StandingAuthorization(
        id = id,
        actions = listOf("send"),
        source = "Main chat",
        reversible = true,
        messages = MessageAuthorization(
            channel = "larkcli",
            identity = identity,
            delegation = AgentCommunicationScope(
                machineId = machineId,
                sessionId = sessionId,
                todoId = todoId,
                recipients = recipients,
                topic = topic,
                expiresAt = "2026-12-20T12:00:00Z",
                allowGroups = true,
                allowEveryone = false,
            ),
        ),
    )

    private fun fakeActions(
        grants: MutableList<StandingAuthorization>,
        revoked: MutableList<String>,
    ): ChatActions = object : ChatActions {
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun info(session: Session) = SessionInfo(
            sessionId = session.sessionId,
            cwd = "/workspace/persona",
            model = "claude-opus-5",
            gitBranch = "main",
            version = "2.1.0",
            contextTokens = 32_000,
            turns = 3,
            outputTokens = 6_400,
        )

        override suspend fun standingAuthorizations(session: Session) = StandingAuthorizationList(1, grants.toList())
        override suspend fun revokeStandingAuthorization(session: Session, id: String) {
            revoked += id
            grants.removeAll { it.id == id }
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun rendersScopedGrantsInSessionOverviewAndRevokesWithoutDismissingSheet() {
        val grants = mutableListOf(
            grant(
                id = "sa_exact",
                machineId = "mac-mini",
                sessionId = "sess-7",
                topic = "Coordinate release sign-off with QA",
            ),
            grant(
                id = "sa_other_machine",
                machineId = "linux-box",
                sessionId = "sess-7",
                topic = "Wrong machine scope",
            ),
        )
        val revoked = mutableListOf<String>()
        var dismissCount = 0
        val actions = fakeActions(grants, revoked)
        val session = Session(
            machineId = "mac-mini~g0a1b2c3d",
            sessionId = "sess-7",
            title = "Release verification",
            cwd = "/workspace/persona",
            agent = "claude",
            state = "working",
            assistant = false,
        )
        val machine = Machine(id = "mac-mini~g0a1b2c3d", name = "Mac Mini", online = true)
        val res = ApplicationProvider.getApplicationContext<Context>().resources

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = remember { ChatChromeState(res, actions, scope, refresh = {}, onClosed = {}) }
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                SessionOverviewSheet(
                    session = session,
                    machine = machine,
                    machines = listOf(machine),
                    childRows = emptyList(),
                    state = chrome,
                    onDismiss = { dismissCount++ },
                )
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Coordinate release sign-off with QA").assertIsDisplayed()
        rule.onNodeWithText("oc_qa_group").assertIsDisplayed()
        rule.onNodeWithText("Mac Mini / sess-7").assertIsDisplayed()
        assertTrue(rule.onAllNodes(hasTestTag("agent-comm-grant-card-sa_other_machine")).fetchSemanticsNodes().isEmpty())

        // Cancel must keep both the grant and the outer SessionOverviewSheet intact.
        rule.onNodeWithTag("session-overview-list").performScrollToKey("agent-comm-grants")
        rule.onNodeWithTag("agent-comm-revoke-sa_exact").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke communication grant?").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertTrue(revoked.isEmpty())
        assertEquals(0, dismissCount)
        rule.onNodeWithTag("session-info-agent-comm-header").assertIsDisplayed()

        // Confirm revokes the grant, removes the section, and keeps SessionOverviewSheet open.
        rule.onNodeWithTag("agent-comm-revoke-sa_exact").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke grant").performClick()
        rule.waitUntil(5_000) { revoked == listOf("sa_exact") }
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isEmpty()
        }
        assertEquals(listOf("sa_exact"), revoked)
        assertEquals(0, dismissCount)
        rule.onNodeWithText("Session overview").assertIsDisplayed()
        rule.onNodeWithText("Environment").assertIsDisplayed()
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun hidesSectionForAssistantSessionAndNonMatchingAgentSession() {
        val grants = mutableListOf(
            grant(id = "sa_exact", machineId = "mac-mini", sessionId = "sess-7", topic = "Exact agent scope"),
        )
        val actions = fakeActions(grants, mutableListOf())
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        val machine = Machine(id = "mac-mini", name = "Mac Mini", online = true)

        val nonMatchingAgent = Session(
            machineId = "mac-mini",
            sessionId = "sess-other",
            title = "Unrelated agent",
            cwd = "/workspace/persona",
            agent = "claude",
            state = "idle",
            assistant = false,
        )
        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = remember { ChatChromeState(res, actions, scope, refresh = {}, onClosed = {}) }
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                SessionOverviewSheet(
                    session = nonMatchingAgent,
                    machine = machine,
                    machines = listOf(machine),
                    childRows = emptyList(),
                    state = chrome,
                    onDismiss = {},
                )
            }
        }
        rule.waitForIdle()
        assertTrue(rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isEmpty())
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun hidesSectionForAssistantSessionEvenWithMatchingIdentifiers() {
        val grants = mutableListOf(
            grant(id = "sa_exact", machineId = "mac-mini", sessionId = "sess-7", topic = "Exact agent scope"),
        )
        val actions = fakeActions(grants, mutableListOf())
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        val machine = Machine(id = "mac-mini", name = "Mac Mini", online = true)
        val assistantSession = Session(
            machineId = "mac-mini",
            sessionId = "sess-7",
            title = "Persona",
            cwd = "/workspace/persona",
            agent = "claude",
            state = "idle",
            assistant = true,
        )

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = remember { ChatChromeState(res, actions, scope, refresh = {}, onClosed = {}) }
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                SessionOverviewSheet(
                    session = assistantSession,
                    machine = machine,
                    machines = listOf(machine),
                    childRows = emptyList(),
                    state = chrome,
                    onDismiss = {},
                )
            }
        }
        rule.waitForIdle()
        assertTrue(rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isEmpty())
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun scrollToSubagentsAccountsForCommunicationGrantsItem() {
        val grants = mutableListOf(
            grant(id = "sa_exact", machineId = "mac-mini", sessionId = "sess-sub", topic = "Release room sync"),
        )
        val actions = fakeActions(grants, mutableListOf())
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        val machine = Machine(id = "mac-mini", name = "Mac Mini", online = true)
        val session = Session(
            machineId = "mac-mini",
            sessionId = "sess-sub",
            title = "Parent agent",
            cwd = "/workspace/persona",
            agent = "claude",
            state = "working",
            assistant = false,
            subagents = listOf(
                Subagent(
                    id = "emb-1",
                    sessionId = "sess-sub@emb-1",
                    description = "Run smoke tests",
                    running = true,
                    startedAt = "2026-12-14T08:00:00Z",
                ),
            ),
        )
        var scrollPending by mutableStateOf(false)
        var scrolled by mutableIntStateOf(0)
        var firstVisible = -1

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = remember { ChatChromeState(res, actions, scope, refresh = {}, onClosed = {}) }
            val listState = rememberLazyListState()
            firstVisible = listState.firstVisibleItemIndex
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                SessionOverviewSheet(
                    session = session,
                    machine = machine,
                    machines = listOf(machine),
                    childRows = emptyList(),
                    state = chrome,
                    listState = listState,
                    scrollToSubagents = scrollPending,
                    onSubagentsScrolled = {
                        scrollPending = false
                        scrolled++
                    },
                    onDismiss = {},
                )
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        scrollPending = true
        rule.waitUntil(5_000) { scrolled == 1 }
        rule.waitForIdle()
        rule.onNodeWithText("Subagents").assertIsDisplayed()
        rule.onNodeWithText("Run smoke tests").assertIsDisplayed()
        // Without hasAgentCommGrants in computeSubagentsHeaderIndex, firstVisible would land on section-context instead of section-subagents.
        assertTrue(firstVisible > 0)
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h840dp-xhdpi")
    fun renderEnLightSessionOverviewShots() {
        val grants = mutableListOf(
            grant(
                id = "sa_en_1",
                machineId = "studio-mac",
                sessionId = "sess-release-01",
                topic = "Coordinate release sign-off with QA",
                identity = "user",
            ),
        )
        val session = Session(
            machineId = "studio-mac",
            sessionId = "sess-release-01",
            title = "Release verification",
            cwd = "/workspace/persona",
            agent = "claude",
            state = "working",
            assistant = false,
        )
        val machine = Machine(id = "studio-mac", name = "Studio Mac", online = true)
        val actions = fakeActions(grants, mutableListOf())
        val res = ApplicationProvider.getApplicationContext<Context>().resources

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = remember { ChatChromeState(res, actions, scope, refresh = {}, onClosed = {}) }
            val layers = remember { InWindowLayers() }
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalInWindowLayers provides layers) {
                    Box(
                        Modifier
                            .width(360.dp)
                            .height(820.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("shot-frame"),
                    ) {
                        SessionOverviewSheet(
                            session = session,
                            machine = machine,
                            machines = listOf(machine),
                            childRows = emptyList(),
                            state = chrome,
                            onDismiss = {},
                        )
                        InWindowLayerHost(layers)
                    }
                }
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        rule.onNodeWithText("Coordinate release sign-off with QA").assertIsDisplayed()
        saveShot("en-light-session-overview-grants.png")

        rule.onNodeWithTag("agent-comm-revoke-sa_en_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke communication grant?").assertIsDisplayed()
        saveShot("en-light-session-overview-revoke-dialog.png")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h840dp-xhdpi")
    fun renderZhDarkSessionOverviewShot() {
        val grants = mutableListOf(
            grant(
                id = "sa_zh_1",
                machineId = "studio-mac",
                sessionId = "sess-release-01",
                topic = "Coordinate release sign-off with QA",
                identity = "user",
            ),
        )
        val session = Session(
            machineId = "studio-mac",
            sessionId = "sess-release-01",
            title = "Release verification",
            cwd = "/workspace/persona",
            agent = "claude",
            state = "working",
            assistant = false,
        )
        val machine = Machine(id = "studio-mac", name = "Studio Mac", online = true)
        val actions = fakeActions(grants, mutableListOf())
        val res = ApplicationProvider.getApplicationContext<Context>().resources

        var scrollToButton by mutableStateOf(false)

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = remember { ChatChromeState(res, actions, scope, refresh = {}, onClosed = {}) }
            val layers = remember { InWindowLayers() }
            val listState = rememberLazyListState()
            LaunchedEffect(scrollToButton) {
                if (scrollToButton) {
                    listState.scrollToItem(2, 600)
                }
            }
            PersonaTheme(style = AppStyle.Glass, darkTheme = true, reduceMotion = true) {
                CompositionLocalProvider(LocalInWindowLayers provides layers) {
                    Box(
                        Modifier
                            .width(360.dp)
                            .height(820.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("shot-frame"),
                    ) {
                        SessionOverviewSheet(
                            session = session,
                            machine = machine,
                            machines = listOf(machine),
                            childRows = emptyList(),
                            state = chrome,
                            listState = listState,
                            onDismiss = {},
                        )
                        InWindowLayerHost(layers)
                    }
                }
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        rule.onNodeWithText("Coordinate release sign-off with QA").assertIsDisplayed()
        saveShot("zh-dark-session-overview-grants.png")

        scrollToButton = true
        rule.waitForIdle()
        rule.onNodeWithTag("agent-comm-revoke-sa_zh_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("确定撤销此通信授权？").assertIsDisplayed()
        saveShot("zh-dark-session-overview-revoke-dialog.png")
    }

    private fun saveShot(filename: String) {
        val dir = System.getenv("PERSONA_SESSION_OVERVIEW_SHOTS_DIR")?.takeIf(String::isNotBlank)
            ?: System.getProperty("persona.sessionOverviewShotsDir")?.takeIf(String::isNotBlank)
            ?: return
        val target = File(dir).apply { mkdirs() }.let { File(it, filename) }
        val bitmap = rule.onNodeWithTag("shot-frame").captureToImage().asAndroidBitmap()
        target.outputStream().use { out ->
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }
}
