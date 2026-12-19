package persona.feature.inbox

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import java.time.ZoneOffset
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.AssistantNotificationsResponse
import persona.core.contracts.PushIntercept
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxEntry
import persona.core.contracts.api.InboxHistoryApi
import persona.core.contracts.api.InboxHistoryFetchResult
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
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
import persona.core.navigation.Navigator

/**
 * 360dp phone-width visual verification for Inbox History across Glass/Brief/Board, light/dark, and en/zh.
 * Writes PNGs only to `-Dpersona.shots=<dir>` (or `build/inbox-history-shots`); never committed to git.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35])
class InboxHistoryShotsTest {
    @get:Rule val rule = createComposeRule()

    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun fakeInbox() = object : InboxRepository {
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(
            InboxSnapshot(
                records = listOf(
                    InboxRecord(
                        InboxItem("m1", kind = "mail", title = "Quarterly review", sender = "Alex", preview = "Looks good", tier = "action", updatedAt = "2026-12-05T11:00:00Z"),
                        sourceLabel = "Mail",
                        source = "mail",
                    ),
                ),
            ),
        )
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

    private fun fakeApi(zh: Boolean) = object : InboxHistoryApi {
        private val items = if (zh) {
            listOf(
                AssistantNotificationRecord(
                    id = "ntf-1",
                    kind = "notify_user",
                    title = "航班值机已开放",
                    body = "明早前往东京的航班已可办理值机，登机口信息已整理。",
                    at = "2026-12-05T11:40:00Z",
                    machineId = "mac-1",
                    sessionId = "s-trip",
                    conversationTitle = "东京行程安排",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
                AssistantNotificationRecord(
                    id = "run:r2",
                    kind = "routine_push",
                    title = "早间简报已生成",
                    body = "今天有 2 个日程、1 封需要跟进的邮件。",
                    taskTitle = "每日早报",
                    at = "2026-12-05T08:00:00Z",
                    machineId = "mac-1",
                    sessionId = "s-brief",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
                ),
            )
        } else {
            listOf(
                AssistantNotificationRecord(
                    id = "ntf-1",
                    kind = "notify_user",
                    title = "Flight check-in is open",
                    body = "Online check-in is open for tomorrow's flight and gate details are saved.",
                    at = "2026-12-05T11:40:00Z",
                    machineId = "mac-1",
                    sessionId = "s-trip",
                    conversationTitle = "Trip planning",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
                AssistantNotificationRecord(
                    id = "run:r2",
                    kind = "routine_push",
                    title = "Morning brief ready",
                    body = "2 calendar events and 1 mail thread to follow up today.",
                    taskTitle = "Daily brief",
                    at = "2026-12-05T08:00:00Z",
                    machineId = "mac-1",
                    sessionId = "s-brief",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
                ),
            )
        }

        private val held = if (zh) {
            listOf(
                PushIntercept(
                    at = "2026-12-05T10:30:00Z",
                    level = "P1",
                    reason = "ln_p1_held",
                    title = "每周账单摘要已归档",
                    body = "没有异常扣款，详情已放入简报。",
                    todoId = "todo-7",
                ),
            )
        } else {
            listOf(
                PushIntercept(
                    at = "2026-12-05T10:30:00Z",
                    level = "P1",
                    reason = "ln_p1_held",
                    title = "Weekly billing summary filed",
                    body = "No unusual charges; full breakdown is queued for your briefing.",
                    todoId = "todo-7",
                ),
            )
        }

        override suspend fun notifications(limit: Int, manager: String?) =
            InboxHistoryFetchResult.Ok(AssistantNotificationsResponse(items))
        override suspend fun setNotificationAck(id: String, handled: Boolean, manager: String?) = null
        override suspend fun pushGradingEnabled(): Boolean = true
        override suspend fun heldPushes() = PushInterceptsResponse(held)
        override fun knownTodoIds(): Set<String> = setOf("todo-7")
    }

    @Test
    @Config(qualifiers = "en-w360dp-h800dp-xhdpi")
    fun captureEnglish360dp() = captureLocale("en", zh = false)

    @Test
    @Config(qualifiers = "zh-w360dp-h800dp-xhdpi")
    fun captureChinese360dp() = captureLocale("zh", zh = true)

    private fun captureLocale(localeTag: String, zh: Boolean) {
        val outDir = System.getProperty("persona.shots")?.let(::File) ?: File("build/inbox-history-shots")
        outDir.mkdirs()
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var landing by mutableStateOf(InboxLanding().apply { openHistory("ntf-1") })
        var run by mutableIntStateOf(0)
        val inbox = fakeInbox()
        val api = fakeApi(zh)

        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                key(run) {
                    CompositionLocalProvider(
                        LocalInboxLanding provides landing,
                        LocalInboxClock provides { Instant.parse("2026-12-05T12:00:00Z") },
                        LocalInboxZone provides ZoneOffset.UTC,
                    ) {
                        Box(
                            Modifier
                                .testTag("history-shot")
                                .width(360.dp)
                                .height(800.dp)
                                .background(PersonaTheme.palette.background),
                        ) {
                            InboxScreen(inbox, navigator, historyApi = api)
                        }
                    }
                }
            }
        }

        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                rule.runOnIdle {
                    style = s
                    dark = d
                    landing = InboxLanding().apply { openHistory("ntf-1") }
                    run++
                }
                rule.waitForIdle()
                savePng(outDir, "history-$localeTag-${s.name.lowercase()}-${if (d) "dark" else "light"}-all-focus.png")
            }
        }

        // Also capture Unhandled filter state on Glass light & dark.
        for (d in listOf(false, true)) {
            rule.runOnIdle {
                style = AppStyle.Glass
                dark = d
                landing = InboxLanding().apply { openHistory() }
                run++
            }
            rule.waitForIdle()
            rule.onNodeWithTag("inbox-history-filter-unhandled").performClick()
            rule.waitForIdle()
            savePng(outDir, "history-$localeTag-glass-${if (d) "dark" else "light"}-unhandled.png")
        }
    }

    private fun savePng(dir: File, filename: String) {
        val bitmap = rule.onNodeWithTag("history-shot").captureToImage().asAndroidBitmap()
        File(dir, filename).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
