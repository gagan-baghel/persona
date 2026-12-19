package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import java.time.ZoneOffset
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.SessionKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.lines.ChatLine
import persona.core.domain.tasks.AssistantExtra
import persona.core.domain.tasks.AssistantLines

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp-xhdpi")
class AssistantBackgroundRecordsTest {
    @get:Rule val rule = createComposeRule()
    private val session = SessionKey("computer", "main")
    private val zone = ZoneOffset.UTC

    @Test fun rendersRoutedMessageStatesAndUnknownFallbackWithoutRawJson() {
        val feed = listOf(
            FeedItem("msg-archived", "main", "2026-11-10T11:30:00Z", "message", "m1", body = buildJsonObject {
                put("sender", "Taylor")
                put("chat", "Project channel")
                put("filed_at", "2026-11-10T11:31:00Z")
                put("draft", "Handled directly in chat.")
            }),
            FeedItem("msg-dismissed", "main", "2026-11-10T11:20:00Z", "message", "m2", body = buildJsonObject {
                put("dismissed_at", "2026-11-10T11:21:00Z")
                put("draft", "Skip sending this draft.")
            }),
            FeedItem("routed-1", "main", "2026-11-10T11:10:00Z", "routed", "todo-1", body = buildJsonObject {
                put("from", "assistant")
                put("title", "Prepare release notes")
                put("text", "Include the accessibility verification summary.")
            }),
            FeedItem("custom-1", "main", "2026-11-10T11:00:00Z", "future_audit", "ref-1", body = buildJsonObject {
                put("summary", "Background policy refreshed.")
                put("placement", buildJsonObject { put("secret_detail", "NEVER_SHOW_JSON") })
                put("prompt", "NEVER_SHOW_PROMPT")
            }),
        )
        val lines = AssistantLines.backgroundLines(emptyList(), feed, zone)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    AssistantBackgroundRecords(
                        lines = lines,
                        session = session,
                        loader = loader,
                        onToggle = {},
                        onFold = {},
                        folding = emptySet(),
                        foldErrors = emptyMap(),
                        onFullText = {},
                        onDismiss = {},
                        zone = zone,
                    )
                }
            }
        }

        rule.onNodeWithTag("background-audit-card-msg-archived").assertIsDisplayed()
        rule.onNodeWithText("Archived").assertIsDisplayed()
        rule.onNodeWithText("Taylor · Project channel").assertIsDisplayed()
        rule.onNodeWithText("Handled directly in chat.").assertIsDisplayed()

        rule.onNodeWithTag("background-audit-card-msg-dismissed").assertIsDisplayed()
        rule.onNodeWithText("Dismissed").assertIsDisplayed()
        rule.onNodeWithText("Skip sending this draft.").assertIsDisplayed()

        rule.onNodeWithTag("background-audit-card-routed-1").assertIsDisplayed()
        rule.onNodeWithText("Routed to task").assertIsDisplayed()
        rule.onNodeWithText("Prepare release notes").assertIsDisplayed()
        rule.onNodeWithText("Include the accessibility verification summary.").assertIsDisplayed()

        rule.onNodeWithTag("background-audit-card-custom-1").assertIsDisplayed()
        rule.onNodeWithText("Background event").assertIsDisplayed()
        rule.onNodeWithText("future_audit").assertIsDisplayed()
        rule.onNodeWithText("Background policy refreshed.").assertIsDisplayed()
        rule.onNodeWithText("NEVER_SHOW_JSON", substring = true).assertDoesNotExist()
        rule.onNodeWithText("NEVER_SHOW_PROMPT", substring = true).assertDoesNotExist()
        rule.onNodeWithText("json", substring = false).assertDoesNotExist()
        rule.onNodeWithText("Send", substring = false).assertDoesNotExist()
        rule.onNodeWithText("Start", substring = false).assertDoesNotExist()
    }

    @Test fun duplicateLineIdsDoNotCrashLazyColumn() {
        val dupA = ChatLine.Extra("feed-dup", AssistantExtra.Feed(FeedItem("dup", "main", "2026-11-10T10:00:00Z", "notice", body = buildJsonObject {
            put("text", "First duplicate notice")
        })))
        val dupB = ChatLine.Extra("feed-dup", AssistantExtra.Feed(FeedItem("dup", "main", "2026-11-10T10:01:00Z", "notice", body = buildJsonObject {
            put("text", "Second duplicate notice")
        })))
        val keyed = uniqueBackgroundDisplayLines(listOf(dupA, dupB))
        assertEquals(listOf("feed-dup", "feed-dup#2"), keyed.map { it.first })

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    AssistantBackgroundRecords(
                        lines = listOf(dupA, dupB),
                        session = session,
                        loader = loader,
                        onToggle = {},
                        onFold = {},
                        folding = emptySet(),
                        foldErrors = emptyMap(),
                        onFullText = {},
                        onDismiss = {},
                        zone = zone,
                    )
                }
            }
        }

        rule.onNodeWithText("First duplicate notice").assertIsDisplayed()
        rule.onNodeWithText("Second duplicate notice").assertIsDisplayed()
    }
}
