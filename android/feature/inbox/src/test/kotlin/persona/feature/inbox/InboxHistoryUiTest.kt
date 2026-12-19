package persona.feature.inbox

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.ZoneOffset
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.PushIntercept
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxEntry
import persona.core.contracts.api.InboxHistoryApi
import persona.core.contracts.api.InboxHistoryFetchResult
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.inbox.InboxInteraction
import persona.core.domain.inbox.InboxItem
import persona.core.inbox.InboxPreferences
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxSnapshot
import persona.core.inbox.LarkConversation
import persona.core.inbox.LarkPart
import persona.core.inbox.ReplyDraft
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget
import persona.core.navigation.AppTab
import persona.core.navigation.ChatRoute
import persona.core.navigation.Navigator
import persona.core.navigation.TodoDetailRoute

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class InboxHistoryUiTest {
    @get:Rule val rule = createComposeRule()

    private val opened = mutableListOf<NavKey>()
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) { opened += key }
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private class FakeInbox(snapshotValue: InboxSnapshot) : InboxRepository {
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(snapshotValue)
        override val connectionState = flowOf(ConnectionState.Online)
        override val preferences = MutableStateFlow(InboxPreferences())
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = error("unused")
    }

    private class FakeHistoryApi(
        var records: MutableList<AssistantNotificationRecord> = mutableListOf(),
        var intercepts: List<PushIntercept> = emptyList(),
        var gradingEnabled: Boolean? = true,
        var unsupported: Boolean = false,
        var failAck: Boolean = false,
        var knownTodos: Set<String> = emptySet(),
    ) : InboxHistoryApi {
        val ackCalls = mutableListOf<Pair<String, Boolean>>()

        override suspend fun notifications(limit: Int, manager: String?): InboxHistoryFetchResult<persona.core.contracts.AssistantNotificationsResponse> {
            if (unsupported) return InboxHistoryFetchResult.Unsupported
            return InboxHistoryFetchResult.Ok(persona.core.contracts.AssistantNotificationsResponse(records.toList()))
        }

        override suspend fun setNotificationAck(id: String, handled: Boolean, manager: String?): AssistantNotificationRecord? {
            ackCalls += id to handled
            if (failAck) throw IllegalStateException("ack failed")
            val state = if (handled) AssistantNotificationAck.HANDLED else AssistantNotificationAck.UNHANDLED
            val idx = records.indexOfFirst { it.id == id }
            if (idx >= 0) {
                records[idx] = records[idx].copy(ack = AssistantNotificationAck(state = state))
                return records[idx]
            }
            return null
        }

        override suspend fun pushGradingEnabled(): Boolean? = gradingEnabled
        override suspend fun heldPushes(): PushInterceptsResponse? =
            if (gradingEnabled == null) null else PushInterceptsResponse(intercepts)
        override fun knownTodoIds(): Set<String> = knownTodos
    }

    private fun sampleSnapshot() = InboxSnapshot(
        records = listOf(
            InboxRecord(
                InboxItem("mail-1", kind = "mail", title = "Quarterly review", sender = "Alex", preview = "Please confirm", tier = "action", updatedAt = "2026-12-05T11:00:00Z"),
                sourceLabel = "Mail",
                source = "mail",
            ),
        ),
        interactions = listOf(
            InboxInteraction(
                id = "ix-pending",
                machineId = "mac-1",
                sessionId = "s-pending",
                createdAt = "2026-12-05T11:30:00Z",
                sessionTitle = "Pending command",
                title = "Approval needed",
                kind = "permission",
            ),
        ),
    )

    @Test fun switchToHistoryReplacesInboxChromeFiltersWithoutCountsAndResetsOnReentry() {
        val landing = InboxLanding()
        val api = FakeHistoryApi(
            records = mutableListOf(
                AssistantNotificationRecord(
                    id = "ntf-1",
                    kind = "notify_user",
                    title = "Flight check-in open",
                    body = "Your boarding pass is ready.",
                    at = "2026-12-05T11:20:00Z",
                    machineId = "mac-1",
                    sessionId = "s-trip",
                    conversationTitle = "Trip plan",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
                AssistantNotificationRecord(
                    id = "run:r2",
                    kind = "routine_push",
                    title = "Morning brief done",
                    taskTitle = "Daily Brief",
                    at = "2026-12-05T08:00:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
                ),
                // Still waiting request: must NOT appear in History.
                AssistantNotificationRecord(
                    id = "ix-pending",
                    kind = "interaction",
                    title = "Should stay in Needs you",
                    at = "2026-12-05T11:30:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
            ),
            intercepts = listOf(
                PushIntercept(
                    at = "2026-12-05T10:30:00Z",
                    level = "P1",
                    reason = "ln_p1_held",
                    title = "Held briefing item",
                    body = "Quietly queued for briefing.",
                    todoId = "todo-7",
                ),
            ),
            knownTodos = setOf("todo-7"),
        )

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalInboxLanding provides landing,
                    LocalInboxClock provides { Instant.parse("2026-12-05T12:00:00Z") },
                    LocalInboxZone provides ZoneOffset.UTC,
                ) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        InboxScreen(FakeInbox(sampleSnapshot()), navigator, historyApi = api)
                    }
                }
            }
        }
        rule.waitForIdle()

        // Default opens on Inbox tab with Inbox item and Inbox More button visible.
        rule.onNodeWithText("Quarterly review").assertIsDisplayed()
        rule.onNodeWithContentDescription("More").assertIsDisplayed()

        // Switch to History tab.
        val inSwitch = hasAnyAncestor(hasTestTag("inbox-view-switch"))
        rule.onNode(inSwitch and hasText("History")).performClick()
        rule.waitForIdle()

        // Inbox list, Inbox filter strip, and Inbox actions are replaced.
        assertEquals(0, rule.onAllNodesWithText("Quarterly review").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Filter").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodes(SemanticsMatcher.expectValue(SemanticsProperties.ContentDescription, listOf("More"))).fetchSemanticsNodes().size)

        // All is first and selected by default; filter labels have NO numeric counts.
        val allChip = rule.onNodeWithTag("inbox-history-filter-all")
        val unhandledChip = rule.onNodeWithTag("inbox-history-filter-unhandled")
        val handledChip = rule.onNodeWithTag("inbox-history-filter-handled")
        allChip.assertIsSelected()
        assertTrue(allChip.fetchSemanticsNode().boundsInRoot.left < unhandledChip.fetchSemanticsNode().boundsInRoot.left)
        assertTrue(unhandledChip.fetchSemanticsNode().boundsInRoot.left < handledChip.fetchSemanticsNode().boundsInRoot.left)
        assertEquals(listOf("All"), allChip.fetchSemanticsNode().config[SemanticsProperties.Text].map { it.text })
        assertEquals(listOf("Unhandled"), unhandledChip.fetchSemanticsNode().config[SemanticsProperties.Text].map { it.text })
        assertEquals(listOf("Handled"), handledChip.fetchSemanticsNode().config[SemanticsProperties.Text].map { it.text })

        // All shows both notifications AND held push with plain-language reason, never the pending interaction.
        rule.onNodeWithText("Flight check-in open").assertIsDisplayed()
        rule.onNodeWithText("Held briefing item").assertIsDisplayed()
        rule.onNodeWithText("Held for your briefing, so it didn't ring").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("Should stay in Needs you").fetchSemanticsNodes().size)

        // Held push has Open to-do (and no Mark handled button).
        rule.onNodeWithText("Open to-do").performClick()
        assertEquals(TodoDetailRoute("todo-7"), opened.last())

        // Unhandled hides handled notification and held push.
        unhandledChip.performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Flight check-in open").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("Held briefing item").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Morning brief done").fetchSemanticsNodes().size)

        // Mark handled moves ntf-1 out of Unhandled and sends POST ack(handled=true).
        rule.onNodeWithTag("inbox-history-ack-ntf-1").performClick()
        rule.waitForIdle()
        assertEquals(listOf("ntf-1" to true), api.ackCalls)
        rule.onNodeWithTag("inbox-history-empty-unhandled").assertIsDisplayed()

        // Handled now shows ntf-1 with Reopen button; tapping Reopen sends ack(handled=false).
        handledChip.performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Flight check-in open").assertIsDisplayed()
        rule.onNode(hasAnyAncestor(hasTestTag("inbox-history-row-ntf-1")) and hasText("Reopen")).assertIsDisplayed()
        rule.onNodeWithTag("inbox-history-ack-ntf-1").performClick()
        rule.waitForIdle()
        assertEquals(listOf("ntf-1" to true, "ntf-1" to false), api.ackCalls)

        // Re-entering the Inbox via default route resets back to the Inbox list (not sticky on History).
        rule.runOnIdle { landing.enter() }
        rule.waitForIdle()
        rule.onNodeWithText("Quarterly review").assertIsDisplayed()
    }

    @Test fun deepLinkOpensHistoryWithFocusHighlightAndOlderHubDegradesGracefully() {
        val landing = InboxLanding().apply { openHistory("run:r2") }
        val api = FakeHistoryApi(
            records = mutableListOf(
                AssistantNotificationRecord(
                    id = "ntf-1",
                    title = "Latest reminder",
                    at = "2026-12-05T11:40:00Z",
                    machineId = "mac-1",
                    sessionId = "s-1",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
                AssistantNotificationRecord(
                    id = "run:r2",
                    kind = "routine_push",
                    title = "Target focused record",
                    at = "2026-12-05T09:00:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
                ),
            ),
            gradingEnabled = null, // Older hub without /push/ln-mode or /push/intercepts -> graceful degradation.
        )

        rule.setContent {
            PersonaTheme(style = AppStyle.Brief, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalInboxLanding provides landing,
                    LocalInboxClock provides { Instant.parse("2026-12-05T12:00:00Z") },
                    LocalInboxZone provides ZoneOffset.UTC,
                ) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        InboxScreen(FakeInbox(sampleSnapshot()), navigator, historyApi = api)
                    }
                }
            }
        }
        rule.waitForIdle()

        // Opens directly on History with run:r2 focused and highlighted; no error from missing push grading route.
        rule.onNodeWithText("Target focused record").assertIsDisplayed()
        rule.onNodeWithTag("inbox-history-row-run:r2")
            .assert(SemanticsMatcher.expectValue(HistoryRowFocusedKey, true))
        rule.onNodeWithTag("inbox-history-row-ntf-1")
            .assert(SemanticsMatcher.expectValue(HistoryRowFocusedKey, false))

        // Open chat button navigates to conversation.
        rule.onNodeWithTag("inbox-history-open-ntf-1").performClick()
        assertTrue(opened.last() is ChatRoute)
    }

    @Test fun unsupportedOldHubShowsCleanUnavailableState() {
        val landing = InboxLanding().apply { openHistory() }
        val api = FakeHistoryApi(unsupported = true, gradingEnabled = null)

        rule.setContent {
            PersonaTheme(style = AppStyle.Board, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalInboxLanding provides landing) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        InboxScreen(FakeInbox(sampleSnapshot()), navigator, historyApi = api)
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-history-unsupported").assertIsDisplayed()
        rule.onNodeWithText("Notifications unavailable").assertIsDisplayed()
    }
}
