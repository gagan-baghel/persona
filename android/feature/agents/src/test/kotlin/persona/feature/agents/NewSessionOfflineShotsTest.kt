package persona.feature.agents

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavKey
import androidx.navigation3.runtime.entryProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.ConnectionState
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AgentsRoute
import persona.core.navigation.SpaceRoute
import java.io.File

/** New session without a hub route (#28445), even when a computer still appears online in the cache. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class NewSessionOfflineShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val sessions = listOf(Session("mac", "review", title = "Review the changes", cwd = "/code/app", state = "working",
        spaceKind = "herdr", spaceId = "w1", spaceName = "app", workspaceId = "w1", slotId = "t1", slotIndex = 1))
    private val machines = listOf(Machine("mac", "Fixture laptop", online = true, icon = "laptop"))
    private val spaceRoute = SpaceRoute("mac/w1", "app")
    private var dark by mutableStateOf(false)

    private val creation = object : AgentCreationService {
        override val scope = "new-session-fixture"
        override suspend fun launchers(machineId: String) = listOf(AgentLauncher("codex"))
        override suspend fun directories(machineId: String, path: String) = AgentDirectories("/code/app")
        override suspend fun start(request: AgentStartRequest, operationId: String) = error("This test only opens the form")
        override suspend fun operation(operationId: String): AgentStartResult = AgentStartResult.Unknown
    }

    @Test fun agentsPencilShowsOfflineMessageInEnglish() = agentsOfflineShots("en")

    @Test
    @Config(sdk = [35], qualifiers = "zh-w400dp-h900dp-xhdpi")
    fun agentsPencilShowsOfflineMessageInChinese() = agentsOfflineShots("zh")

    @Test fun spaceNewTabShowsOfflineMessage() {
        show(spaceRoute)
        tapSpaceNewTab()
        assertOfflineDialog()
        closeOfflineDialog()
    }

    @Test fun agentsPencilOpensCreationFormWithService() {
        show(AgentsRoute, creation)
        tapAgentsPencil()
        assertCreationForm()
    }

    @Test fun spaceNewTabOpensCreationFormWithService() {
        show(spaceRoute, creation)
        tapSpaceNewTab()
        assertCreationForm()
    }

    private fun show(route: NavKey, service: AgentCreationService? = null) {
        val wiring = object : AgentsWiring {
            override val state = MutableStateFlow(AgentsWiringState(creation = service))
        }
        val connection = if (service == null) ConnectionState.WaitingForNetwork else ConnectionState.Online
        val dependencies = agentsDependencies(sessions, machines, connectionState = connection, wiring = wiring)
        val provider = entryProvider<NavKey> {
            agentsEntries(NoNavigation, dependencies)
            spaceEntries(NoNavigation, dependencies)
        }
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHomeChrome provides agentsHomeChrome.takeIf { route == AgentsRoute }) {
                    provider(route).Content()
                }
            }
        }
    }

    private fun tapAgentsPencil() {
        rule.onNodeWithContentDescription(rule.activity.getString(R.string.agents_action_new_session))
            .assertIsDisplayed().performClick()
    }

    private fun tapSpaceNewTab() {
        val label = rule.activity.getString(R.string.agents_space_new_tab_card)
        rule.waitUntil(5_000) { rule.onAllNodesWithText(label).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText(label).assertIsDisplayed().performClick()
    }

    private fun agentsOfflineShots(language: String) {
        assertEquals(language, rule.activity.resources.configuration.locales[0].language)
        show(AgentsRoute)
        for (night in listOf(false, true)) {
            rule.runOnIdle { dark = night }
            tapAgentsPencil()
            assertOfflineDialog()
            save("agents-new-session-offline-$language-${if (night) "dark" else "light"}")
            closeOfflineDialog()
        }
    }

    private fun dialogText(id: Int) = rule.onNode(hasText(rule.activity.getString(id)) and hasAnyAncestor(isDialog()))

    private fun assertOfflineDialog() {
        dialogText(R.string.agents_action_new_session).assertIsDisplayed()
        dialogText(R.string.agents_new_session_offline).assertIsDisplayed()
        dialogText(persona.core.designsystem.R.string.designsystem_cancel).assertDoesNotExist()
    }

    private fun closeOfflineDialog() {
        dialogText(R.string.agents_close).assertIsDisplayed().performClick()
        rule.onNode(isDialog()).assertDoesNotExist()
    }

    private fun assertCreationForm() {
        dialogText(R.string.agents_new_start).assertIsDisplayed()
        dialogText(R.string.agents_new_session_offline).assertDoesNotExist()
    }

    private fun save(name: String) {
        val out = File(System.getProperty("persona.shots") ?: "build/new-session-offline-shots").also { it.mkdirs() }
        val bitmap = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        File(out, "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }
}
