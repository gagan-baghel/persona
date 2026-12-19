package persona.feature.assistant.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.AgentSkill
import persona.core.contracts.api.AssistantSkills
import persona.core.contracts.api.CapabilityBudgetAdvertisement
import persona.core.contracts.api.CapabilityBudgetClient
import persona.core.contracts.api.CapabilityBudgetProfile
import persona.core.contracts.api.CapabilityBudgetProjection
import persona.core.contracts.api.CapabilityBudgetSource
import persona.core.contracts.api.CapabilityBudgetUnit
import persona.core.contracts.api.CapabilityLoadingReason
import persona.core.contracts.api.CapabilityLoadingState
import persona.core.contracts.api.CapabilityPin
import persona.core.contracts.api.CapabilityPinMode
import persona.core.contracts.api.CapabilityPinScene
import persona.core.contracts.api.CapabilityRecommendation
import persona.core.contracts.api.CapabilityScene
import persona.core.contracts.api.CapabilitySource
import persona.core.contracts.api.CapabilityUsage
import persona.core.contracts.api.CapabilityUsageCounts
import persona.core.contracts.api.CapabilityUsageEntry
import persona.core.contracts.api.CapabilityUsageKind
import persona.core.contracts.api.CapabilityVisibility
import persona.core.contracts.api.CapabilityWindow
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagedMcpServer
import persona.core.contracts.api.ManagedMcpServers
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.McpServerEnablement
import persona.core.contracts.api.McpServerSource
import persona.core.contracts.api.McpServerUpdate
import persona.core.contracts.api.McpTransport
import persona.core.contracts.api.ToolSurfaceMode
import persona.core.contracts.api.ToolSurfaceSource
import persona.core.contracts.api.ToolSurfaceStatus
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class SkillsCapabilitiesUiAndShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun shotsDir(): File =
        File(System.getProperty("persona.shots") ?: "build/skills-mcp-shots").also { it.mkdirs() }

    private fun sampleSkillsState() = SkillsState(
        list = AssistantSkills(
            machineId = "workstation",
            machine = "MacBook Pro",
            skills = listOf(
                AgentSkill("code-review", "Review pull requests and check architecture guards.", "builtin"),
                AgentSkill("release-notes", "Draft bilingual release notes from merged PRs.", "user"),
            ),
        ),
    )

    private fun sampleUsage(scene: CapabilityScene = CapabilityScene.MAIN) = CapabilityUsage(
        window = CapabilityWindow.DAYS_7,
        startDay = "2026-12-08",
        endDay = "2026-12-14",
        scene = scene,
        loadingScene = scene,
        eagerContextBytes = if (scene == CapabilityScene.ALL) 0 else 18432,
        recommendedBudgetBytes = if (scene == CapabilityScene.ALL) 0 else 16384,
        totals = CapabilityUsageCounts(
            callsTotal = 86,
            callsDirect = 62,
            callsFolded = 24,
            callsError = 2,
            foldRate = 0.28,
            errorRate = 0.023,
            avgDurationMs = 185.0,
        ),
        budgetProjection = if (scene == CapabilityScene.ALL) null else CapabilityBudgetProjection(
            source = CapabilityBudgetSource.SESSION,
            unit = CapabilityBudgetUnit.WEIGHTED_BYTES,
            profiles = listOf(
                CapabilityBudgetProfile(
                    client = CapabilityBudgetClient.ANTIGRAVITY,
                    startupBudgetBytes = 24576,
                    discoveryBudgetBytes = 12288,
                    eagerContextBytes = 18432,
                    discoverySpareBytes = 6144,
                    lastAdvertised = CapabilityBudgetAdvertisement("r4", 18432, 2, 6144),
                ),
                CapabilityBudgetProfile(
                    client = CapabilityBudgetClient.CLAUDE_CODE,
                    startupBudgetBytes = 16384,
                    discoveryBudgetBytes = 8192,
                    eagerContextBytes = 14336,
                    discoverySpareBytes = 2048,
                ),
            ),
        ),
        items = listOf(
            CapabilityUsageEntry(
                name = "todo_list",
                kind = CapabilityUsageKind.TOOL,
                source = CapabilitySource.PERSONA,
                counts = CapabilityUsageCounts(callsTotal = 44, callsDirect = 38, callsFolded = 6, foldRate = 0.14, avgDurationMs = 72.0),
                schemaBytes = 1520,
                effectiveState = if (scene == CapabilityScene.ALL) CapabilityLoadingState.AGGREGATE else CapabilityLoadingState.EAGER,
                defaultState = if (scene == CapabilityScene.ALL) CapabilityLoadingState.AGGREGATE else CapabilityLoadingState.FOLDED,
                pinOverride = if (scene == CapabilityScene.ALL) CapabilityPinMode.DEFAULT else CapabilityPinMode.PINNED,
                sensitiveLocked = false,
                recommendation = CapabilityRecommendation.NONE,
                loadingReason = CapabilityLoadingReason.PINNED,
                description = "List open tasks and filter by direction or state.",
                visibility = if (scene == CapabilityScene.ALL) null else CapabilityVisibility.ALLOWED,
            ),
            CapabilityUsageEntry(
                name = "kb_search",
                kind = CapabilityUsageKind.TOOL,
                source = CapabilitySource.EXTENSION,
                counts = CapabilityUsageCounts(callsTotal = 26, callsDirect = 8, callsFolded = 18, foldRate = 0.69, errorRate = 0.04, callsError = 1, avgDurationMs = 240.0),
                schemaBytes = 1940,
                effectiveState = if (scene == CapabilityScene.ALL) CapabilityLoadingState.AGGREGATE else CapabilityLoadingState.FOLDED,
                defaultState = if (scene == CapabilityScene.ALL) CapabilityLoadingState.AGGREGATE else CapabilityLoadingState.FOLDED,
                pinOverride = CapabilityPinMode.DEFAULT,
                sensitiveLocked = false,
                recommendation = if (scene == CapabilityScene.ALL) CapabilityRecommendation.NONE else CapabilityRecommendation.PIN,
                loadingReason = CapabilityLoadingReason.BUDGET,
                description = "Search knowledge base notes and project docs.",
                visibility = if (scene == CapabilityScene.ALL) null else CapabilityVisibility.ALLOWED,
            ),
            CapabilityUsageEntry(
                name = "device_shell",
                kind = CapabilityUsageKind.TOOL,
                source = CapabilitySource.PHONE,
                counts = CapabilityUsageCounts(callsTotal = 5, callsDirect = 0, callsFolded = 5, foldRate = 1.0, avgDurationMs = 410.0),
                schemaBytes = 980,
                effectiveState = if (scene == CapabilityScene.ALL) CapabilityLoadingState.AGGREGATE else CapabilityLoadingState.FOLDED,
                defaultState = if (scene == CapabilityScene.ALL) CapabilityLoadingState.AGGREGATE else CapabilityLoadingState.FOLDED,
                pinOverride = CapabilityPinMode.DEFAULT,
                sensitiveLocked = true,
                recommendation = CapabilityRecommendation.NONE,
                loadingReason = CapabilityLoadingReason.LOCKED,
                visibility = if (scene == CapabilityScene.ALL) null else CapabilityVisibility.ALLOWED,
            ),
        ),
    )

    private fun sampleMcpServers() = ManagedMcpServers(
        extensionsAvailable = true,
        servers = listOf(
            ManagedMcpServer(
                name = "github-mcp",
                source = McpServerSource.CUSTOM,
                transport = McpTransport.STDIO,
                command = "npx",
                enabled = true,
                pinMode = CapabilityPinMode.PINNED,
                envKeys = listOf("GITHUB_TOKEN", "GITHUB_HOST"),
                hasSecrets = true,
            ),
            ManagedMcpServer(
                name = "docs-remote",
                source = McpServerSource.CUSTOM,
                transport = McpTransport.HTTP,
                urlHost = "mcp.example.com",
                enabled = false,
                pinMode = CapabilityPinMode.DEFAULT,
                envKeys = emptyList(),
                hasSecrets = false,
            ),
            ManagedMcpServer(
                name = "calendar-ext",
                source = McpServerSource.EXTENSION,
                extensionId = "calendar",
                transport = McpTransport.STDIO,
                command = "calendar-mcp",
                enabled = true,
                pinMode = CapabilityPinMode.DEFAULT,
                envKeys = emptyList(),
                hasSecrets = false,
            ),
        ),
    )

    private fun sampleCapState(scene: CapabilityScene = CapabilityScene.MAIN) = SkillsCapabilitiesUiState(
        manager = "assistant",
        window = CapabilityWindow.DAYS_7,
        scene = scene,
        usage = sampleUsage(scene),
        overrides = listOf(CapabilityPin(CapabilityUsageKind.TOOL, "todo_list", CapabilityPinScene.MAIN, CapabilityPinMode.PINNED)),
        toolSurface = ToolSurfaceStatus(
            configuredMode = ToolSurfaceMode.COMPACT,
            effectiveMode = ToolSurfaceMode.COMPACT,
            source = ToolSurfaceSource.SETTINGS,
            includesDirections = true,
        ),
        mcpServers = sampleMcpServers(),
    )

    private fun capture(tag: String, fileName: String) {
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        try {
            File(shotsDir(), "$fileName.png").outputStream().use { out ->
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
        } finally {
            bitmap.recycle()
        }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h920dp-xhdpi")
    @Test fun interactiveBudgetPinResetReadOnlyAndMcpCrudFlows() {
        var capState by mutableStateOf(sampleCapState())
        var surfaceRequested: ToolSurfaceMode? = null
        val pinClicks = mutableListOf<Pair<String, CapabilityPinMode>>()
        var resetConfirmed = false
        val mcpSaved = mutableListOf<McpServerUpdate>()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    SkillsPart(
                        skillsState = sampleSkillsState(),
                        capState = capState,
                        machineName = "MacBook Pro",
                        onBack = {},
                        onRefresh = {},
                        onWindowChange = { w -> capState = capState.copy(window = w) },
                        onSceneChange = { s -> capState = sampleCapState(s) },
                        onToolSurfaceChange = { surfaceRequested = it },
                        onToolPinChange = { entry, mode -> pinClicks += entry.name to mode },
                        onToolVisibilityToggle = { _, _ -> },
                        onResetAllPins = { resetConfirmed = true },
                        onSaveMcpServer = { upd, _ -> mcpSaved += upd; null },
                        onRetryUsage = {},
                        onRetrySurface = {},
                        onRetryMcp = {},
                    )
                }
            }
        }

        // 1. Budget card + over-budget warning + runtime budget projection expansion
        rule.onNodeWithTag("cap-budget-figures").assertIsDisplayed()
        rule.onNodeWithTag("cap-budget-projection-toggle").performClick()
        rule.onNodeWithText("Antigravity", substring = true).assertIsDisplayed()

        // 2. Tool Surface switch opens confirmation dialog
        rule.onNodeWithTag("cap-tool-surface-switch").performClick()
        rule.onNodeWithText("Change").performClick()
        assertEquals(ToolSurfaceMode.LEGACY, surfaceRequested)

        // 3. Reset all pins opens confirmation dialog
        rule.onNodeWithTag("cap-reset-all-button").performClick()
        rule.onNodeWithText("Reset all").performClick()
        assertTrue(resetConfirmed)

        // 4. Tri-state pin click on kb_search
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("cap-pin-tool-kb_search-pinned"))
        rule.onNodeWithTag("cap-pin-tool-kb_search-pinned").performClick()
        assertEquals(listOf("kb_search" to CapabilityPinMode.PINNED), pinClicks)

        // 5. Switch to read-only ALL scene: hides pin controls and shows read-only notice
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("cap-scene-all"))
        rule.onNodeWithTag("cap-scene-all").performClick()
        rule.onNodeWithTag("cap-aggregate-readonly-notice").assertIsDisplayed()
        rule.onNodeWithTag("cap-pin-tool-kb_search-pinned").assertDoesNotExist()

        // Switch back to MAIN for MCP tab CRUD
        rule.onNodeWithTag("cap-scene-main").performClick()

        // 6. Switch to External MCP tab -> Add Custom MCP -> Validate & Submit
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("cap-section-tabs"))
        rule.onNodeWithText("External MCP", substring = true).performClick()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("cap-mcp-add-button"))
        rule.onNodeWithTag("cap-mcp-add-button").performClick()
        rule.onNodeWithTag("cap-mcp-editor-sheet").assertIsDisplayed()

        // Empty submit triggers inline validation error
        rule.onNodeWithTag("cap-mcp-editor-submit").performClick()
        rule.onNodeWithTag("cap-mcp-editor-error").assertIsDisplayed()

        // Fill valid HTTP custom MCP server and submit
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("cap-mcp-field-name"))).performTextInput("notion-mcp")
        rule.onNodeWithTag("cap-mcp-transport-http").performClick()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("cap-mcp-field-url")))
            .performTextInput("https://mcp.notion.example/sse")
        rule.onNodeWithTag("cap-mcp-editor-submit").performClick()
        assertEquals(1, mcpSaved.size)
        assertEquals("notion-mcp", mcpSaved[0].name)
        assertEquals(McpTransport.HTTP, mcpSaved[0].transport)
        assertEquals(McpServerEnablement.ENABLED, mcpSaved[0].enabled)

        // 7. Delete custom MCP opens confirmation dialog
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("cap-mcp-delete-github-mcp"))
        rule.onNodeWithTag("cap-mcp-delete-github-mcp").performClick()
        rule.onAllNodesWithText("Delete").onLast().performClick()
        assertEquals(2, mcpSaved.size)
        assertTrue(mcpSaved[1].delete)
        assertEquals("github-mcp", mcpSaved[1].name)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    @Test fun captureThreeStylesLightAndDark360dpEnglish() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("skills-shot-root").fillMaxSize().background(PersonaTheme.palette.background)) {
                        SkillsPart(
                            skillsState = sampleSkillsState(),
                            capState = sampleCapState(),
                            machineName = "MacBook Pro",
                            onBack = {},
                            onRefresh = {},
                            onWindowChange = {},
                            onSceneChange = {},
                            onToolSurfaceChange = {},
                            onToolPinChange = { _, _ -> },
                            onToolVisibilityToggle = { _, _ -> },
                            onResetAllPins = {},
                            onSaveMcpServer = { _, _ -> null },
                            onRetryUsage = {},
                            onRetrySurface = {},
                            onRetryMcp = {},
                        )
                    }
                }
            }
        }
        for (appStyle in listOf(AppStyle.Glass, AppStyle.Brief, AppStyle.Board)) {
            for (isDark in listOf(false, true)) {
                rule.runOnIdle {
                    style = appStyle
                    dark = isDark
                }
                val suffix = "${appStyle.name.lowercase()}-${if (isDark) "dark" else "light"}"
                capture("skills-shot-root", "skills-en-360dp-$suffix")
            }
        }
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
    @Test fun captureSimplifiedChinese360dpAndMcpList() {
        var tabMcp by mutableStateOf(false)
        var dark by mutableStateOf(false)
        var capState by mutableStateOf(sampleCapState())
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("skills-zh-root").fillMaxSize().background(PersonaTheme.palette.background)) {
                        SkillsPart(
                            skillsState = sampleSkillsState(),
                            capState = capState,
                            machineName = "MacBook Pro",
                            onBack = {},
                            onRefresh = {},
                            onWindowChange = {},
                            onSceneChange = {},
                            onToolSurfaceChange = {},
                            onToolPinChange = { _, _ -> },
                            onToolVisibilityToggle = { _, _ -> },
                            onResetAllPins = {},
                            onSaveMcpServer = { _, _ -> null },
                            onRetryUsage = {},
                            onRetrySurface = {},
                            onRetryMcp = {},
                            initialTabIsMcp = tabMcp,
                        )
                    }
                }
            }
        }
        capture("skills-zh-root", "skills-zh-360dp-glass-light")
        rule.runOnIdle { dark = true }
        capture("skills-zh-root", "skills-zh-360dp-glass-dark")
        rule.onNodeWithText("外部 MCP", substring = true).performClick()
        capture("skills-zh-root", "skills-zh-360dp-mcp-tab-dark")
        rule.runOnIdle {
            capState = sampleCapState().copy(
                mcpServers = null,
                mcpUnsupported = true,
                usageUnsupported = false,
            )
        }
        rule.onNodeWithText("外部 MCP").assertIsDisplayed()
        rule.onNodeWithText("外部 MCP 0").assertDoesNotExist()
        rule.onNodeWithTag("cap-mcp-unsupported-notice").assertIsDisplayed()
        rule.onNodeWithTag("cap-mcp-add-button").assertDoesNotExist()
        capture("skills-zh-root", "skills-partial-mcp-unsupported-zh-360dp-dark")
    }

    @Config(sdk = [35], qualifiers = "ja-w360dp-h1200dp-xhdpi")
    @Test fun captureJapanese360dp() {
        var style by mutableStateOf(AppStyle.Brief)
        var capState by mutableStateOf(sampleCapState())
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("skills-ja-root").fillMaxSize().background(PersonaTheme.palette.background)) {
                        SkillsPart(
                            skillsState = sampleSkillsState(),
                            capState = capState,
                            machineName = "MacBook Pro",
                            onBack = {},
                            onRefresh = {},
                            onWindowChange = {},
                            onSceneChange = {},
                            onToolSurfaceChange = {},
                            onToolPinChange = { _, _ -> },
                            onToolVisibilityToggle = { _, _ -> },
                            onResetAllPins = {},
                            onSaveMcpServer = { _, _ -> null },
                            onRetryUsage = {},
                            onRetrySurface = {},
                            onRetryMcp = {},
                        )
                    }
                }
            }
        }
        capture("skills-ja-root", "skills-ja-360dp-brief-light")
        rule.runOnIdle {
            style = AppStyle.Board
            capState = sampleCapState().copy(
                usage = null,
                overrides = emptyList(),
                usageUnsupported = true,
                mcpUnsupported = false,
            )
        }
        rule.onNodeWithText("Persona ツール").assertIsDisplayed()
        rule.onNodeWithText("Persona ツール 0").assertDoesNotExist()
        rule.onNodeWithTag("cap-tools-unsupported-notice").assertIsDisplayed()
        capture("skills-ja-root", "skills-partial-tools-unsupported-ja-360dp-light")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1140dp-xhdpi")
    @Test fun captureManagedMcpEditSheet360dpLightAndDark() {
        var dark by mutableStateOf(false)
        val existingServer = sampleMcpServers().servers.first()
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("mcp-sheet-root").fillMaxSize().background(PersonaTheme.palette.background)) {
                        ManagedMcpEditorSheet(
                            keyNonce = 1,
                            existing = existingServer,
                            onDismiss = {},
                            onSubmit = { null },
                        )
                    }
                }
            }
        }
        capture("cap-mcp-editor-sheet", "skills-mcp-editor-360dp-light")
        rule.runOnIdle { dark = true }
        capture("cap-mcp-editor-sheet", "skills-mcp-editor-360dp-dark")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    @Test fun partialHubUnsupportedHidesControlsAndZeroCounts() {
        val mcpUnsupportedState = sampleCapState().copy(
            mcpServers = null,
            mcpUnsupported = true,
            usageUnsupported = false,
        )
        val usageUnsupportedState = sampleCapState().copy(
            usage = null,
            overrides = emptyList(),
            usageUnsupported = true,
            mcpUnsupported = false,
        )
        var scenario by mutableStateOf(0)
        var dark by mutableStateOf(false)
        rule.setContent {
            val style = if (scenario == 0) AppStyle.Glass else AppStyle.Brief
            val capState = if (scenario == 0) mcpUnsupportedState else usageUnsupportedState
            val startMcp = scenario == 0
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val roster = ManagerRoster(listOf(HubManager("assistant", "Persona", online = true, isDefault = true)), "assistant")
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    key(scenario) {
                        Box(Modifier.testTag("partial-unsupported-root").fillMaxSize().background(PersonaTheme.palette.background)) {
                            SkillsPart(
                                skillsState = sampleSkillsState(),
                                capState = capState,
                                machineName = "MacBook Pro",
                                onBack = {},
                                onRefresh = {},
                                onWindowChange = {},
                                onSceneChange = {},
                                onToolSurfaceChange = {},
                                onToolPinChange = { _, _ -> },
                                onToolVisibilityToggle = { _, _ -> },
                                onResetAllPins = {},
                                onSaveMcpServer = { _, _ -> null },
                                onRetryUsage = {},
                                onRetrySurface = {},
                                onRetryMcp = {},
                                initialTabIsMcp = startMcp,
                            )
                        }
                    }
                }
            }
        }

        // Case 1: MCP unsupported while usage analytics remain supported
        rule.onNodeWithText("External MCP").assertIsDisplayed()
        rule.onNodeWithText("External MCP 0").assertDoesNotExist()
        rule.onNodeWithTag("cap-mcp-unsupported-notice").assertIsDisplayed()
        rule.onNodeWithTag("cap-mcp-add-button").assertDoesNotExist()
        rule.onNodeWithText("Filter MCP servers").assertDoesNotExist()
        capture("partial-unsupported-root", "skills-partial-mcp-unsupported-en-360dp-light")
        rule.runOnIdle { dark = true }
        capture("partial-unsupported-root", "skills-partial-mcp-unsupported-en-360dp-dark")

        // Case 2: Usage unsupported while managed MCP remains supported
        rule.runOnIdle {
            scenario = 1
            dark = false
        }
        rule.onNodeWithText("Persona Tools").assertIsDisplayed()
        rule.onNodeWithText("Persona Tools 0").assertDoesNotExist()
        rule.onNodeWithTag("cap-budget-card").assertDoesNotExist()
        rule.onNodeWithTag("cap-tools-unsupported-notice").assertIsDisplayed()
        rule.onNodeWithText("Filter tools").assertDoesNotExist()
        capture("partial-unsupported-root", "skills-partial-tools-unsupported-en-360dp-light")
        rule.runOnIdle { dark = true }
        capture("partial-unsupported-root", "skills-partial-tools-unsupported-en-360dp-dark")

        // Switching to External MCP tab still exposes managed MCP controls
        rule.onNodeWithText("External MCP", substring = true).performClick()
        rule.onNodeWithTag("cap-mcp-add-button").assertIsDisplayed()
    }
}
