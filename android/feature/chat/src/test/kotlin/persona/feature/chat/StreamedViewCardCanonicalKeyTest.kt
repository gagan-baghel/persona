package persona.feature.chat

import androidx.compose.foundation.clickable
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertHasClickAction
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalViewBlocks
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.ViewBlocks
import persona.core.domain.views.AssistantViewStore

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class StreamedViewCardCanonicalKeyTest {
    @get:Rule val rule = createComposeRule()

    @Test fun streamedPersonaViewCardUnlocksWhenCanonicalIdSettlesWithoutResettingRowState() {
        val draftId = "realtime-delta:m1/s1:1#0"
        val canonicalId = "segment:reply-1#0"
        val store = AssistantViewStore()
        store.block("s1", "$canonicalId/0")
        store.block("s1", "$canonicalId/1")

        val seenKeys = mutableListOf<String>()
        val clickedKeys = mutableListOf<String>()
        val blocks = ViewBlocks(
            parse = { _, _ -> null },
            draw = {},
            block = { key, _, complete ->
                seenKeys += key
                val all by store.state.collectAsState()
                val registered = complete && all["s1"]?.blocks?.contains(key) == true
                val index = key.substringAfterLast("/")
                Text(
                    text = if (registered) "Card $index unlocked" else "Card $index locked",
                    modifier = Modifier
                        .testTag("card-$index")
                        .let { if (registered) it.clickable { clickedKeys += key } else it },
                )
            },
        )

        val reply = Item(
            id = draftId,
            seq = 2,
            role = "assistant",
            kind = "text",
            text = """Pick an option:

```persona-view
{"fallback":"First card","sections":[{"items":[{"type":"row","title":"First","action":{"id":"a1","reply":"First"}}]}]}
```

```persona-view
{"fallback":"Second card","sections":[{"items":[{"type":"row","title":"Second","action":{"id":"a2","reply":"Second"}}]}]}
```""".trimIndent(),
        )

        var canonicalItemIds by mutableStateOf<Map<String, String>>(emptyMap())
        var rowTokens = 0
        var lastToken = -1

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalViewBlocks provides blocks,
                    LocalCanonicalItemIds provides canonicalItemIds,
                ) {
                    MessageContent(reply, user = false) { target ->
                        lastToken = remember(target.id) { ++rowTokens }
                    }
                }
            }
        }

        rule.onNodeWithTag("card-0").assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithTag("card-1").assertIsDisplayed().assertHasNoClickAction()
        assertEquals(1, lastToken)
        assertTrue("$draftId/0" in seenKeys)

        rule.runOnIdle {
            canonicalItemIds = mapOf(draftId to canonicalId)
        }

        rule.onNodeWithText("Card 0 unlocked").assertIsDisplayed().assertHasClickAction().performClick()
        rule.onNodeWithText("Card 1 unlocked").assertIsDisplayed().assertHasClickAction().performClick()
        assertEquals(listOf("$canonicalId/0", "$canonicalId/1"), clickedKeys)
        // Keeping display item.id unchanged preserves row state without flicker/recreation.
        assertEquals(1, lastToken)
        assertEquals(1, rowTokens)
    }

    @Test fun forkQuickActionUsesSettledCanonicalIdAndRejectsUnsettledOrPositionalIds() {
        val draftId = "realtime-delta:m1/s1:1#0"
        val reply = Item(id = draftId, seq = 2, role = "assistant", kind = "text", text = "Completed reply")
        val menu = MessageMenuState()
        val forkedIds = mutableListOf<String>()
        menu.fork = { forkedIds += it }
        val rowActions = ChatRowActions(
            session = SessionKey("m1", "s1"),
            fullText = { "" },
            openPath = null,
            paths = null,
            photos = null,
            menu = menu,
            pictures = { emptyList() },
            openImages = { _, _ -> },
            retryLineId = null,
            onRetry = {},
        )

        var canonicalItemIds by mutableStateOf<Map<String, String>>(emptyMap())
        var capturedTarget: MessageTarget? = null

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalChatRowActions provides rowActions,
                    LocalCanonicalItemIds provides canonicalItemIds,
                ) {
                    MessageContent(reply, user = false) { target ->
                        capturedTarget = target
                        ReplyActionFooter(reply, target, streaming = false, usage = null)
                    }
                }
            }
        }

        // Unsettled realtime-delta draft is not forkable.
        rule.waitForIdle()
        assertEquals(draftId, capturedTarget!!.id)
        assertEquals(draftId, capturedTarget!!.canonicalId)
        assertFalse(MessageAction.Fork in messageActions(capturedTarget!!, writes = true, forward = false, extras = MessageExtras(fork = true)))
        rule.onNodeWithTag("reply-action-$draftId-fork").assertDoesNotExist()

        // Settled positional transcript ID is also not forkable.
        rule.runOnIdle { canonicalItemIds = mapOf(draftId to "line12#0") }
        rule.waitForIdle()
        assertFalse(MessageAction.Fork in messageActions(capturedTarget!!, writes = true, forward = false, extras = MessageExtras(fork = true)))
        rule.onNodeWithTag("reply-action-$draftId-fork").assertDoesNotExist()

        // Settled segment transcript ID enables Fork and dispatches the canonical ID.
        rule.runOnIdle { canonicalItemIds = mapOf(draftId to "segment:reply-1#0") }
        rule.waitForIdle()
        assertTrue(MessageAction.Fork in messageActions(capturedTarget!!, writes = true, forward = false, extras = MessageExtras(fork = true)))
        rule.onNodeWithTag("reply-action-$draftId-fork").assertIsDisplayed().performClick()
        assertEquals(listOf("segment:reply-1#0"), forkedIds)
    }
}
