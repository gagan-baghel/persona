package persona.feature.inbox

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SenderOption
import persona.core.contracts.api.InboxEntry
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.InboxSnapshot
import persona.core.inbox.LarkConversation
import persona.core.inbox.LarkPart
import persona.core.inbox.OutboundSendersSnapshot
import persona.core.inbox.ReplyDraft
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class InboxOutboundSendersUiTest {
    @get:Rule val rule = createComposeRule()

    private class AsyncSendersRepo(
        private val firstDeferred: CompletableDeferred<OutboundSendersSnapshot?>,
        private val onForceRefresh: suspend () -> OutboundSendersSnapshot?,
    ) : InboxRepository {
        override val entries: StateFlow<List<InboxEntry>> = MutableStateFlow(emptyList())
        override val snapshot: StateFlow<InboxSnapshot> = MutableStateFlow(InboxSnapshot())
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?): Flow<LarkConversation> = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = ""
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun inboxSenders(itemId: String, version: Long?, force: Boolean): OutboundSendersSnapshot? =
            if (force) onForceRefresh() else firstDeferred.await()
    }

    @Test
    fun firstFrameBlocksBlindSendShowsLoadingAndRefreshFailurePreservesPriorSnapshot() {
        val firstFetch = CompletableDeferred<OutboundSendersSnapshot?>()
        val repo = AsyncSendersRepo(
            firstDeferred = firstFetch,
            onForceRefresh = { throw HubFailure(HubError.Server, "temporary 502", status = 502) },
        )
        lateinit var latestHolder: OutboundSenderPickerState
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val holder = rememberInboxSenders(repo, itemId = "item-1", version = 1L, enabled = true)
                latestHolder = holder
                OutboundSenderPicker(holder = holder)
            }
        }

        // Frame 1: loading is synchronously true (blocks blind send) and lightweight loading text renders.
        assertTrue(latestHolder.loading)
        assertFalse(latestHolder.selection.canSend)
        rule.onNodeWithTag("inbox-sender-loading").assertIsDisplayed()

        // Complete initial load -> options appear and canSend becomes true.
        val bot = SenderOption(key = "bot:1", label = "Bot", connector = "larkcli", identity = "bot")
        val user = SenderOption(key = "user:1", label = "Me", connector = "lark", identity = "user")
        firstFetch.complete(OutboundSendersSnapshot(options = listOf(bot, user), defaultSender = "bot:1"))
        rule.waitUntil(5_000) { !latestHolder.loading && latestHolder.selection.hasOptions }
        assertTrue(latestHolder.selection.canSend)
        assertEquals("bot:1", latestHolder.selection.effectiveKey)

        // Force refresh hits transient 502 -> MUST retain previous non-null snapshot (never blank out & fail open)!
        rule.runOnIdle { latestHolder.refreshAfterInvalidation() }
        rule.waitUntil(5_000) { !latestHolder.loading }
        assertTrue(latestHolder.selection.hasOptions)
        assertEquals("bot:1", latestHolder.selection.effectiveKey)
    }

    @Test
    fun pickerShowsPersonalHintAndServerHintIndependentlyAndCompactShowsDisabledReason() {
        val userWithHint = SenderOption(
            key = "user:1",
            label = "Personal",
            connector = "lark",
            identity = "user",
            hint = "Server notice: message goes to external group",
        )
        val disabledBot = SenderOption(
            key = "bot:1",
            label = "Bot",
            connector = "larkcli",
            identity = "bot",
            disabled = true,
            unavailableReason = "Bot not in this chat",
        )
        val holder = OutboundSenderPickerState(
            initialSnapshot = OutboundSendersSnapshot(
                options = listOf(userWithHint, disabledBot),
                defaultSender = "user:1",
            ),
            initialLoading = false,
            onInvalidateAndReload = {},
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                OutboundSenderPicker(holder = holder, compact = true)
            }
        }

        // Both personal-identity warning AND server hint must render simultaneously (never masked by ?:).
        rule.onNodeWithText("This will send a message or reply as you.").assertIsDisplayed()
        rule.onNodeWithText("Server notice: message goes to external group").assertIsDisplayed()
        // Compact mode must surface disabled option's unavailableReason clearly.
        rule.onNodeWithTag("inbox-sender-disabled-reason-bot:1").assertIsDisplayed()
        rule.onNodeWithText("Bot: Bot not in this chat").assertIsDisplayed()
    }
}
