package persona.feature.chat

import android.graphics.Bitmap
import android.graphics.Canvas
import android.view.View
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.designsystem.*
import java.io.File

/**
 * Robolectric native-graphics screenshot tests for Issue #26554 acceptance scenes:
 * 1. Fresh hub (only sharing address missing) — phone 360dp + wide 840dp, light & dark
 * 2. Multi-person hub (device approval + sharing address listed together) — light & dark
 * 3. Short create form (lossless Markdown preview with `render_markdown` and `~/dir`) — light & dark
 * 4. Active link row with Copy / Stop sharing + folded stopped/expired links — light & dark
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class AgentShareShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun capture(name: String, forceDir: File? = null) {
        rule.waitForIdle()
        @Suppress("UNCHECKED_CAST")
        val bitmap = rule.runOnIdle {
            val global = Class.forName("android.view.WindowManagerGlobal")
            val instance = global.getMethod("getInstance").invoke(null)
            val views = global.getDeclaredField("mViews").apply { isAccessible = true }.get(instance) as List<View>
            assertTrue("No real sheet window", views.size > 1)
            Bitmap.createBitmap(views.first().width, views.first().height, Bitmap.Config.ARGB_8888).also { image ->
                val canvas = Canvas(image)
                views.forEach { view ->
                    val position = IntArray(2).also { view.getLocationOnScreen(it) }
                    canvas.save()
                    canvas.translate(position[0].toFloat(), position[1].toFloat())
                    view.draw(canvas)
                    canvas.restore()
                }
            }
        }
        val background = bitmap.getPixel(1, 1)
        var different = 0
        for (y in 0 until bitmap.height step 7) for (x in 0 until bitmap.width step 7) {
            if (bitmap.getPixel(x, y) != background) different++
        }
        assertTrue("Empty native preview for $name", different > 100)
        val envDir = (System.getenv("PERSONA_SHARE_SHOTS_DIR") ?: System.getProperty("persona.share.shots.dir"))
            ?.takeIf { it.isNotBlank() }?.let(::File)
        val outDir = (forceDir ?: envDir ?: File("build/agent-share-shots")).also { it.mkdirs() }
        val file = File(outDir, "$name.png")
        file.outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private fun renderSheet(
        api: AgentShares,
        dark: Boolean,
        wide: Boolean = false,
        title: String = "Release checklist",
        style: AppStyle = AppStyle.Glass,
    ) {
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalWindowLayout provides WindowLayout(regular = wide)) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        AgentShareSheet(
                            session = SessionKey("synthetic-machine", "synthetic-session"),
                            api = remember { api },
                            onDismiss = {},
                            title = title,
                            computerName = "Workstation",
                        )
                    }
                }
            }
        }
    }

    private fun freshHubApi() = ShareModelApi().apply {
        liveShares = emptyList()
        hubUrl = "https://proxy.example.com"
        siteResponse = SharingSite(origin = "", ready = false, privateNetwork = true, canEdit = true)
    }

    private fun multiPersonHubApi() = ShareModelApi().apply {
        liveShares = emptyList()
        listError = AgentShareFailure("owner_enrollment_required", 403)
        catalogError = AgentShareFailure("owner_enrollment_required", 403)
        siteResponse = SharingSite(origin = "", ready = false, privateNetwork = true, canEdit = false, reason = "needs_admin")
    }

    private fun createFormApi() = ShareModelApi().apply {
        liveShares = emptyList()
        insecureTransport = true
        siteResponse = SharingSite(origin = "http://share.example.test", source = SharingSite.SOURCE_SETTINGS, ready = true, http = true, canEdit = true)
        catalogResponse = ShareCatalog(
            canShare = true,
            canIncludeFuture = true,
            snapshotId = "synthetic-snapshot",
            snapshotVersion = "v1",
            expiresAt = "2099-01-01T00:00:00Z",
            complete = true,
            totalMessages = 4,
            omittedMessages = 1,
            omissions = listOf("tool_output"),
            omissionCounts = mapOf("tool_output" to 2),
            firstMessageAt = "2026-12-10T09:00:00Z",
            lastMessageAt = "2026-12-10T09:18:00Z",
            recentMessages = listOf(
                ShareMessage("m1", "user", "Check render_markdown in ~/dir and verify 2 * 3 stays intact."),
                ShareMessage("m2", "assistant", "Updated **render_markdown** in `~/dir` and verified *lossless* output."),
            ),
            requiresInsecureTransportAck = true,
            transportWarning = "This sharing address uses HTTP, so the link and messages travel without encryption.",
            messages = listOf(
                ShareCatalogMessage("m1", "user", "Check render_markdown in ~/dir and verify 2 * 3 stays intact.", true),
                ShareCatalogMessage("m2", "assistant", "Updated **render_markdown** in `~/dir` and verified *lossless* output.", true),
            ),
        )
    }

    private fun verbatimTitleAndTableApi() = ShareModelApi().apply {
        liveShares = emptyList()
        siteResponse = SharingSite(origin = "https://persona.example.com", source = SharingSite.SOURCE_DEFAULT, ready = true)
        catalogResponse = ShareCatalog(
            canShare = true,
            canIncludeFuture = true,
            snapshotId = "synthetic-snapshot",
            snapshotVersion = "v1",
            expiresAt = "2099-01-01T00:00:00Z",
            complete = true,
            totalMessages = 2,
            firstMessageAt = "2026-12-10T09:00:00Z",
            lastMessageAt = "2026-12-10T09:05:00Z",
            recentMessages = listOf(
                ShareMessage(
                    "m1",
                    "user",
                    "Run each verbatim:\n1) find ~/project -not -path '*/.*' | sort\n2) du -sh ~/project/*",
                ),
                ShareMessage(
                    "m2",
                    "assistant",
                    "Here is a summary.\n\n| Item | Notes |\n| --- | --- |\n| Calendar | Meetings and reminders |",
                ),
            ),
            messages = listOf(
                ShareCatalogMessage(
                    "m1",
                    "user",
                    "Run each verbatim:\n1) find ~/project -not -path '*/.*' | sort\n2) du -sh ~/project/*",
                    true,
                ),
                ShareCatalogMessage(
                    "m2",
                    "assistant",
                    "Here is a summary.\n\n| Item | Notes |\n| --- | --- |\n| Calendar | Meetings and reminders |",
                    true,
                ),
            ),
        )
    }

    private fun activeLinksApi(): ShareModelApi {
        val active = syntheticShare(publicUrl = "https://persona.example.com/share/${"a".repeat(64)}").copy(
            shareId = "active-1",
            selection = ShareSelectionSummary("all", 6),
            showTools = true,
            includeFuture = true,
            publicationStatus = "live",
            expiresAt = "2026-12-17T12:00:00Z",
        )
        val stopped = syntheticShare(status = "revoked", publicUrl = null).copy(
            shareId = "stopped-1",
            selection = ShareSelectionSummary("individual", 2),
            updatedAt = "2026-12-11T10:00:00Z",
        )
        val expired = syntheticShare(status = "expired", publicUrl = null).copy(
            shareId = "expired-1",
            selection = ShareSelectionSummary("all", 4),
            updatedAt = "2026-12-09T08:00:00Z",
        )
        return ShareModelApi().apply {
            share = active
            liveShares = listOf(active, stopped, expired)
            siteResponse = SharingSite(origin = "https://persona.example.com", source = SharingSite.SOURCE_DEFAULT, ready = true)
        }
    }

    @Test fun freshHubPhoneLight() {
        renderSheet(freshHubApi(), dark = false, wide = false)
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        capture("01-fresh-hub-phone-360dp-light")
    }

    @Test fun freshHubPhoneDark() {
        renderSheet(freshHubApi(), dark = true, wide = false)
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        capture("01-fresh-hub-phone-360dp-dark")
    }

    @Config(qualifiers = "en-w840dp-h780dp-xhdpi")
    @Test fun freshHubWideLight() {
        renderSheet(freshHubApi(), dark = false, wide = true)
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        capture("01-fresh-hub-wide-840dp-light")
    }

    @Config(qualifiers = "en-w840dp-h780dp-xhdpi")
    @Test fun freshHubWideDark() {
        renderSheet(freshHubApi(), dark = true, wide = true)
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        capture("01-fresh-hub-wide-840dp-dark")
    }

    @Test fun multiPersonHubPhoneLight() {
        renderSheet(multiPersonHubApi(), dark = false, wide = false)
        rule.onNodeWithText("Allow this device to share").assertExists()
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        capture("02-multi-person-phone-360dp-light")
    }

    @Test fun multiPersonHubPhoneDark() {
        renderSheet(multiPersonHubApi(), dark = true, wide = false)
        rule.onNodeWithText("Allow this device to share").assertExists()
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        capture("02-multi-person-phone-360dp-dark")
    }

    @Test fun createFormPhoneLight() {
        renderSheet(createFormApi(), dark = false, wide = false)
        rule.onNodeWithText("Updated render_markdown in ~/dir", substring = true).assertExists()
        rule.onNodeWithTag("agent-share-http-warning").assertExists()
        capture("03-create-form-phone-360dp-light")
    }

    @Test fun createFormPhoneDark() {
        renderSheet(createFormApi(), dark = true, wide = false)
        rule.onNodeWithText("Updated render_markdown in ~/dir", substring = true).assertExists()
        capture("03-create-form-phone-360dp-dark")
    }

    @Test fun activeLinksPhoneLight() {
        renderSheet(activeLinksApi(), dark = false, wide = false)
        rule.onNodeWithTag("agent-share-row-active-1").assertExists()
        rule.onNodeWithTag("agent-share-stop-active-1").assertExists()
        rule.onNodeWithTag("agent-share-past-toggle").assertExists()
        capture("04-active-links-phone-360dp-light")
    }

    @Test fun activeLinksPhoneDark() {
        renderSheet(activeLinksApi(), dark = true, wide = false)
        rule.onNodeWithTag("agent-share-row-active-1").assertExists()
        rule.onNodeWithTag("agent-share-stop-active-1").assertExists()
        capture("04-active-links-phone-360dp-dark")
    }

    @Config(qualifiers = "en-w840dp-h780dp-xhdpi")
    @Test fun activeLinksWideLight() {
        renderSheet(activeLinksApi(), dark = false, wide = true)
        rule.onNodeWithTag("agent-share-row-active-1").assertExists()
        capture("04-active-links-wide-840dp-light")
    }

    @Config(qualifiers = "en-w840dp-h780dp-xhdpi")
    @Test fun activeLinksWideDark() {
        renderSheet(activeLinksApi(), dark = true, wide = true)
        rule.onNodeWithTag("agent-share-row-active-1").assertExists()
        capture("04-active-links-wide-840dp-dark")
    }

    private fun runVerbatimStyleShot(style: AppStyle, dark: Boolean, fileName: String) {
        renderSheet(
            verbatimTitleAndTableApi(),
            dark = dark,
            wide = false,
            title = "Read-only folder check",
            style = style,
        )
        rule.onNodeWithTag("agent-share-summary-title").assertTextEquals("Read-only folder check")
        rule.onNodeWithTag("agent-share-snippet-plain")
            .assertTextContains("find ~/project -not -path '*/.*' | sort", substring = true)
        rule.onNodeWithTag("agent-share-snippet-markdown")
            .assertTextContains("Calendar · Meetings and reminders", substring = true)
        capture(fileName)
    }

    @Test fun verbatimTitleAndTableGlassLight() =
        runVerbatimStyleShot(AppStyle.Glass, dark = false, fileName = "05-verbatim-share-glass-360dp-light")

    @Test fun verbatimTitleAndTableGlassDark() =
        runVerbatimStyleShot(AppStyle.Glass, dark = true, fileName = "05-verbatim-share-glass-360dp-dark")

    @Test fun verbatimTitleAndTableBriefLight() =
        runVerbatimStyleShot(AppStyle.Brief, dark = false, fileName = "05-verbatim-share-brief-360dp-light")

    @Test fun verbatimTitleAndTableBriefDark() =
        runVerbatimStyleShot(AppStyle.Brief, dark = true, fileName = "05-verbatim-share-brief-360dp-dark")

    @Test fun verbatimTitleAndTableBoardLight() =
        runVerbatimStyleShot(AppStyle.Board, dark = false, fileName = "05-verbatim-share-board-360dp-light")

    @Test fun verbatimTitleAndTableBoardDark() =
        runVerbatimStyleShot(AppStyle.Board, dark = true, fileName = "05-verbatim-share-board-360dp-dark")

    private fun assistantSpeakerApi() = ShareModelApi().apply {
        targetKind = ShareTargetKind.Assistant
        liveShares = emptyList()
        siteResponse = SharingSite(origin = "https://persona.example.com", source = SharingSite.SOURCE_DEFAULT, ready = true)
        catalogResponse = ShareCatalog(
            canShare = true,
            canIncludeFuture = true,
            snapshotId = "synthetic-snapshot",
            snapshotVersion = "v1",
            expiresAt = "2099-01-01T00:00:00Z",
            complete = true,
            totalMessages = 2,
            firstMessageAt = "2026-12-10T09:00:00Z",
            lastMessageAt = "2026-12-10T09:05:00Z",
            agentLabel = "Persona",
            recentMessages = listOf(
                ShareMessage("m1", "user", "Summarize today's agenda and keep ~/notes/plan.md verbatim."),
                ShareMessage("m2", "assistant", "Here is **today's agenda** with two priorities and `~/notes/plan.md` intact."),
            ),
            messages = listOf(
                ShareCatalogMessage("m1", "user", "Summarize today's agenda and keep ~/notes/plan.md verbatim.", true),
                ShareCatalogMessage("m2", "assistant", "Here is **today's agenda** with two priorities and `~/notes/plan.md` intact.", true),
            ),
        )
    }

    private fun runAssistantSpeakerStyleShot(style: AppStyle, dark: Boolean, fileName: String) {
        renderSheet(
            assistantSpeakerApi(),
            dark = dark,
            wide = false,
            title = "Daily agenda",
            style = style,
        )
        rule.onNodeWithTag("agent-share-summary-title").assertTextEquals("Daily agenda")
        rule.onAllNodesWithText("You").assertCountEquals(1)
        rule.onAllNodesWithText("Persona").assertCountEquals(1)
        rule.onAllNodesWithText("Agent").assertCountEquals(0)
        capture(fileName)
    }

    @Test fun assistantSpeakerGlassLight() =
        runAssistantSpeakerStyleShot(AppStyle.Glass, dark = false, fileName = "06-assistant-speaker-glass-360dp-light")

    @Test fun assistantSpeakerGlassDark() =
        runAssistantSpeakerStyleShot(AppStyle.Glass, dark = true, fileName = "06-assistant-speaker-glass-360dp-dark")

    @Test fun assistantSpeakerBriefLight() =
        runAssistantSpeakerStyleShot(AppStyle.Brief, dark = false, fileName = "06-assistant-speaker-brief-360dp-light")

    @Test fun assistantSpeakerBriefDark() =
        runAssistantSpeakerStyleShot(AppStyle.Brief, dark = true, fileName = "06-assistant-speaker-brief-360dp-dark")

    @Test fun assistantSpeakerBoardLight() =
        runAssistantSpeakerStyleShot(AppStyle.Board, dark = false, fileName = "06-assistant-speaker-board-360dp-light")

    @Test fun assistantSpeakerBoardDark() =
        runAssistantSpeakerStyleShot(AppStyle.Board, dark = true, fileName = "06-assistant-speaker-board-360dp-dark")
}
