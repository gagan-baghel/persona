package persona.feature.inbox

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.material3.LocalRippleConfiguration
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.isPopup
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import java.time.temporal.ChronoUnit
import androidx.compose.runtime.LaunchedEffect
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.InboxFolder
import persona.core.contracts.InboxFolderBy
import persona.core.contracts.InboxFolderMove
import persona.core.contracts.InboxFolderSettingsPatch
import persona.core.contracts.InboxFolderState
import persona.core.contracts.InboxFolders
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.InboxEntry
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.inbox.InboxItem
import persona.core.inbox.InboxConnectorRef
import persona.core.inbox.InboxPreferences
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxSnapshot
import persona.core.inbox.LarkContentSource
import persona.core.inbox.LarkConversation
import persona.core.inbox.LarkPart
import persona.core.inbox.ReplyDraft
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

/**
 * Robolectric Compose UI verification and 360dp light/dark + en/zh screenshot suite for Inbox folders:
 * folder breadcrumb/child bar + row badges, Move to folder sheet, Folders rules settings sheet,
 * interactive filtering/moving/saving, and old-hub 404 degradation.
 *
 * Export directory: `-Dpersona.shots=<dir>` (defaults to `build/inbox-folders-shots`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class InboxFoldersUiAndShotsTest {
    @get:Rule val rule = createComposeRule()

    private val now = Instant.now().truncatedTo(ChronoUnit.SECONDS)
    private fun ago(minutes: Long) = now.minus(minutes, ChronoUnit.MINUTES).toString()

    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun outDir(): File = File(
        System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS") ?: "build/inbox-folders-shots",
    ).also { it.mkdirs() }

    private fun savePng(name: String, bitmap: Bitmap) {
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun sampleRecords(english: Boolean): List<InboxRecord> = if (english) {
        listOf(
            InboxRecord(
                item = InboxItem(
                    id = "r1", account = "feishu", kind = "dm",
                    title = "Release checklist before Friday deploy",
                    sender = "Alex Chen",
                    preview = "Please confirm the rollback steps and monitoring checks.",
                    summary = "Waiting for your sign-off on the release checklist.",
                    tier = "action", status = "action", updatedAt = ago(8),
                    folder = "work/alerts/engine", folderBy = InboxFolderBy.MODEL,
                ),
                sourceLabel = "Lark", source = "lark",
            ),
            InboxRecord(
                item = InboxItem(
                    id = "r2", account = "gh", kind = "pull",
                    title = "Review API timeout hardening PR",
                    sender = "Review Bot",
                    preview = "All checks passed; ready for final review.",
                    summary = "Needs your approval to merge.",
                    tier = "action", status = "action", updatedAt = ago(22),
                    folder = "work/reviews", folderBy = InboxFolderBy.USER,
                ),
                sourceLabel = "GitHub", source = "github",
                connector = InboxConnectorRef("pr-1", label = "Pull request"),
            ),
            InboxRecord(
                item = InboxItem(
                    id = "r3", account = "acc1", kind = "mail",
                    title = "Q4 design sync agenda",
                    sender = "Design Team",
                    preview = "Attached slides and action items for Tuesday.",
                    tier = "action", status = "action", updatedAt = ago(45),
                    folder = "projects/mobile", folderBy = InboxFolderBy.MODEL,
                ),
                sourceLabel = "work@example.com", source = "mail",
            ),
            InboxRecord(
                item = InboxItem(
                    id = "r4", account = "acc1", kind = "mail",
                    title = "Quarterly security reminder",
                    sender = "IT Desk",
                    preview = "Please rotate your backup passkey this month.",
                    tier = "action", status = "action", updatedAt = ago(75),
                    folder = null, folderBy = null,
                ),
                sourceLabel = "work@example.com", source = "mail",
            ),
        )
    } else {
        listOf(
            InboxRecord(
                item = InboxItem(
                    id = "r1", account = "feishu", kind = "dm",
                    title = "周五发版前需要确认的三件事",
                    sender = "示例同事甲",
                    preview = "请确认回滚方案和监控告警阈值是否已经更新。",
                    summary = "需要你确认是否同意按计划发布。",
                    tier = "action", status = "action", updatedAt = ago(8),
                    folder = "work/alerts/engine", folderBy = InboxFolderBy.MODEL,
                ),
                sourceLabel = "飞书", source = "lark",
            ),
            InboxRecord(
                item = InboxItem(
                    id = "r2", account = "gh", kind = "pull",
                    title = "接口超时保护方案评审",
                    sender = "构建助手",
                    preview = "自动化测试已全部通过，等待最终合入确认。",
                    summary = "等待你确认后即可合入。",
                    tier = "action", status = "action", updatedAt = ago(22),
                    folder = "work/reviews", folderBy = InboxFolderBy.USER,
                ),
                sourceLabel = "GitHub", source = "github",
                connector = InboxConnectorRef("pr-1", label = "Pull request"),
            ),
            InboxRecord(
                item = InboxItem(
                    id = "r3", account = "acc1", kind = "mail",
                    title = "下周设计评审议程",
                    sender = "设计团队",
                    preview = "附件包含最新交互稿与待确认事项。",
                    tier = "action", status = "action", updatedAt = ago(45),
                    folder = "projects/mobile", folderBy = InboxFolderBy.MODEL,
                ),
                sourceLabel = "work@example.com", source = "mail",
            ),
            InboxRecord(
                item = InboxItem(
                    id = "r4", account = "acc1", kind = "mail",
                    title = "季度安全提醒",
                    sender = "示例通知",
                    preview = "请在本月内完成备用密钥检查。",
                    tier = "action", status = "action", updatedAt = ago(75),
                    folder = null, folderBy = null,
                ),
                sourceLabel = "work@example.com", source = "mail",
            ),
        )
    }

    private class FakeUiInboxRepo(
        initialRecords: List<InboxRecord>,
        initialPrefs: InboxPreferences = InboxPreferences(),
        initialFolderState: InboxFolderState? = InboxFolderState(
            enabled = true,
            rules = "Build alerts go to work/alerts; code reviews go to work/reviews",
            folders = listOf(
                InboxFolder("work/alerts/engine", 3, 2),
                InboxFolder("work/reviews", 2, 1),
                InboxFolder("projects/mobile", 1, 1),
            ),
        ),
    ) : InboxRepository {
        val prefs = MutableStateFlow(initialPrefs)
        override val preferences = prefs
        override suspend fun savePreferences(value: InboxPreferences) { prefs.value = value }
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(InboxSnapshot(records = initialRecords))
        override val connectionState = flowOf(ConnectionState.Online)
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = ""

        var folderState: InboxFolderState? = initialFolderState
        var foldersHandler: (suspend (String?) -> InboxFolderState?)? = null
        val movedCalls = mutableListOf<Pair<String, InboxFolderMove>>()
        val savedPatches = mutableListOf<InboxFolderSettingsPatch>()

        override suspend fun inboxFolders(manager: String?): InboxFolderState? =
            foldersHandler?.invoke(manager) ?: folderState

        override suspend fun updateInboxFolders(patch: InboxFolderSettingsPatch, manager: String?): InboxFolderState {
            savedPatches += patch
            val current = folderState ?: InboxFolderState()
            val next = current.copy(
                enabled = patch.enabled ?: current.enabled,
                rules = patch.rules ?: current.rules,
            )
            folderState = next
            return next
        }

        override suspend fun moveInboxItemFolder(record: InboxRecord, move: InboxFolderMove): InboxRecord {
            movedCalls += record.item.id to move
            val (folder, by) = when (move) {
                is InboxFolderMove.Set -> InboxFolders.normalizeFolder(move.path) to InboxFolderBy.USER
                InboxFolderMove.Unfiled -> "" to InboxFolderBy.USER
                InboxFolderMove.LetAiDecide -> null to null
            }
            val updated = record.copy(item = record.item.copy(folder = folder, folderBy = by))
            snapshot.value = snapshot.value.copy(
                records = snapshot.value.records.map { if (it.item.id == updated.item.id) updated else it },
            )
            return updated
        }
    }

    private fun captureSheet(name: String) {
        val matcher = listOf(isDialog(), isPopup()).first { rule.onAllNodes(it).fetchSemanticsNodes().isNotEmpty() }
        val bitmap = rule.onAllNodes(matcher).onLast().captureToImage().asAndroidBitmap()
        savePng(name, bitmap)
    }

    @Test fun inboxFoldersListFilteringAndEnglishLightShot360dp() {
        val repo = FakeUiInboxRepo(sampleRecords(english = true))
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).testTag("shot").background(PersonaTheme.palette.background)) {
                        InboxScreen(repo, navigator)
                    }
                }
            }
        }
        rule.waitForIdle()

        // Root shows folder bar, child folder pills, Unfiled, and all 4 rows
        rule.onNodeWithTag("inbox-folder-bar").assertIsDisplayed()
        rule.onNodeWithTag("inbox-folder-child-work").assertIsDisplayed()
        rule.onNodeWithTag("inbox-folder-unfiled").assertIsDisplayed()
        rule.onNodeWithText("Release checklist before Friday deploy").assertIsDisplayed()

        // Tap "work" child pill -> filters to work/* items, shows breadcrumb work + child pills alerts, reviews
        rule.onNodeWithTag("inbox-folder-child-work").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-folder-crumb-work").assertIsDisplayed()
        rule.onNodeWithTag("inbox-folder-child-work/alerts").assertIsDisplayed()
        rule.onNodeWithTag("inbox-folder-child-work/reviews").assertIsDisplayed()
        rule.onNodeWithText("Release checklist before Friday deploy").assertIsDisplayed()
        rule.onNodeWithText("Review API timeout hardening PR").assertIsDisplayed()
        rule.onNodeWithText("Quarterly security reminder").assertDoesNotExist()

        // Capture 360dp Light English screenshot with breadcrumbs + child pills + row folder badges
        savePng("inbox-folders-list-en-light", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Tap "All folders" crumb -> returns to root and shows Unfiled again
        rule.onNodeWithTag("inbox-folder-crumb-all").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-folder-unfiled").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Quarterly security reminder").assertIsDisplayed()
        rule.onNodeWithText("Release checklist before Friday deploy").assertDoesNotExist()
    }

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun inboxFoldersListChineseDarkShot360dp() {
        val repo = FakeUiInboxRepo(sampleRecords(english = false))
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = true, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).testTag("shot").background(PersonaTheme.palette.background)) {
                        InboxScreen(repo, navigator)
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-folder-bar").assertIsDisplayed()
        rule.onNodeWithText("全部文件夹").assertIsDisplayed()
        rule.onNodeWithText("未归档").assertIsDisplayed()
        savePng("inbox-folders-list-zh-dark", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }

    @Test fun moveFolderSheetInteractionAndEnglishLightShot360dp() {
        val records = sampleRecords(english = true)
        val repo = FakeUiInboxRepo(records)
        val controller = InboxFoldersController(repo)
        var open by mutableStateOf(true)
        val known = listOf("projects", "projects/mobile", "work", "work/alerts", "work/alerts/engine", "work/reviews")

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        if (open) {
                            InboxMoveFolderSheet(
                                record = records.first(),
                                knownFolders = known,
                                controller = controller,
                                onDismiss = { open = false },
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-move-folder-sheet").assertIsDisplayed()
        rule.onNodeWithTag("inbox-move-folder-unfiled").assertIsEnabled()
        rule.onNodeWithTag("inbox-move-folder-auto").assertIsEnabled()

        // Capture 360dp Light English screenshot of Move to folder sheet
        captureSheet("inbox-folders-move-en-light")

        // Invalid path disables Move button
        rule.onNode(hasSetTextAction()).performTextClearance()
        rule.onNode(hasSetTextAction()).performTextInput(" /// ../ ")
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-move-folder-confirm").assertIsNotEnabled()

        // Valid custom path enables Move button and dispatches normalized move
        rule.onNode(hasSetTextAction()).performTextClearance()
        rule.onNode(hasSetTextAction()).performTextInput(" work//builds ")
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-move-folder-confirm").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(listOf("r1" to InboxFolderMove.Set("work/builds")), repo.movedCalls)
    }

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun moveFolderSheetChineseDarkShot360dp() {
        val records = sampleRecords(english = false)
        val repo = FakeUiInboxRepo(records)
        val controller = InboxFoldersController(repo)
        val known = listOf("projects", "projects/mobile", "work", "work/alerts", "work/alerts/engine", "work/reviews")

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = true, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        InboxMoveFolderSheet(
                            record = records.first(),
                            knownFolders = known,
                            controller = controller,
                            onDismiss = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithText("移动到文件夹").assertIsDisplayed()
        rule.onNodeWithText("不归入文件夹").assertIsDisplayed()
        rule.onNodeWithText("交给 AI").assertIsDisplayed()
        captureSheet("inbox-folders-move-zh-dark")

        // Tap "交给 AI" -> sends LetAiDecide
        rule.onNodeWithTag("inbox-move-folder-auto").performClick()
        rule.waitForIdle()
        assertEquals(listOf("r1" to InboxFolderMove.LetAiDecide), repo.movedCalls)
    }

    @Test fun folderSettingsSheetSaveAndEnglishLightShot360dp() {
        val repo = FakeUiInboxRepo(sampleRecords(english = true))
        val controller = InboxFoldersController(repo)
        var dismissed = false

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        InboxFolderSettingsSheet(
                            controller = controller,
                            manager = null,
                            onDismiss = { dismissed = true },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-folder-settings-sheet").assertIsDisplayed()
        rule.onNodeWithText("File items automatically").assertIsDisplayed()
        captureSheet("inbox-folders-settings-en-light")

        // Toggle switch and save
        rule.onNodeWithTag("inbox-folder-settings-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-folder-settings-save").performClick()
        rule.waitForIdle()

        assertTrue(dismissed)
        assertEquals(1, repo.savedPatches.size)
        assertEquals(false, repo.savedPatches.single().enabled)
    }

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun folderSettingsSheetChineseDarkShot360dp() {
        val repo = FakeUiInboxRepo(
            sampleRecords(english = false),
            initialFolderState = InboxFolderState(
                enabled = true,
                rules = "构建告警归入 work/alerts，评审通知归入 work/reviews",
                folders = emptyList(),
            ),
        )
        val controller = InboxFoldersController(repo)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = true, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        InboxFolderSettingsSheet(
                            controller = controller,
                            manager = null,
                            onDismiss = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithText("自动归档").assertIsDisplayed()
        rule.onNodeWithText("归档规则").assertIsDisplayed()
        captureSheet("inbox-folders-settings-zh-dark")
    }

    private fun fakeContentSource(scopeName: String): LarkContentSource {
        val empty = JsonObject(emptyMap())
        val transport = object : InboxAssistantTransport {
            override val scope: String = scopeName
            override suspend fun inbox(): JsonObject = empty
            override suspend fun setDone(itemId: String, done: Boolean): JsonObject = empty
            override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = empty
            override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = empty
            override suspend fun assistant(): JsonObject = empty
            override suspend fun createConversation(main: Boolean): JsonObject = empty
            override suspend fun pins(): JsonObject = empty
            override suspend fun mutes(): JsonObject = empty
            override suspend fun readDocument(url: String) = throw UnsupportedOperationException()
            override suspend fun media(ref: String) = ByteArray(0)
            override suspend fun documentMedia(ref: String) = ByteArray(0)
            override suspend fun avatar(ref: String) = ByteArray(0)
        }
        return LarkContentSource(transport)
    }

    @Test fun settingsSheetPopulatesRulesWhenOpenedDuringInFlightLoad() {
        val deferred = CompletableDeferred<InboxFolderState>()
        val repo = FakeUiInboxRepo(sampleRecords(english = true), initialFolderState = null).apply {
            foldersHandler = { deferred.await() }
        }
        val controller = InboxFoldersController(repo)
        var showSheet by mutableStateOf(false)
        var dismissed = false

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                LaunchedEffect(Unit) { controller.load(null) }
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    if (showSheet) {
                        InboxFolderSettingsSheet(
                            controller = controller,
                            manager = null,
                            onDismiss = { dismissed = true },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        assertTrue(controller.loading)

        // Open sheet while InboxScreen's initial load is still in flight
        Snapshot.withMutableSnapshot { showSheet = true }
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-folder-settings-sheet").assertIsDisplayed()

        // In-flight load completes -> sheet must populate enabled + rules rather than defaults
        deferred.complete(
            InboxFolderState(
                enabled = true,
                rules = "Keep existing production rules",
                folders = emptyList(),
            ),
        )
        rule.waitForIdle()

        rule.onNodeWithText("Keep existing production rules").assertIsDisplayed()
        rule.onNodeWithTag("inbox-folder-settings-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertTrue(dismissed)
        assertEquals(1, repo.savedPatches.size)
        assertEquals(true, repo.savedPatches.single().enabled)
        assertEquals("Keep existing production rules", repo.savedPatches.single().rules)
    }

    @Test fun moveFolderSheetPreservesTypedInputWhenSuggestionsRefreshInBackground() {
        val records = sampleRecords(english = true)
        val repo = FakeUiInboxRepo(
            records,
            initialFolderState = InboxFolderState(
                enabled = true,
                rules = "",
                folders = listOf(InboxFolder("team/oncall", 1, 1)),
            ),
        )
        val controller = InboxFoldersController(repo)
        var known by mutableStateOf(listOf("work/alerts", "work/reviews"))
        var loadHubFolders by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                LaunchedEffect(loadHubFolders) { if (loadHubFolders) controller.load(null) }
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    InboxMoveFolderSheet(
                        record = records.first(),
                        knownFolders = known,
                        controller = controller,
                        onDismiss = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNode(hasSetTextAction()).performTextClearance()
        rule.onNode(hasSetTextAction()).performTextInput("team/")
        rule.waitForIdle()

        // Background SSE/inbox refresh updates both knownFolders and controller.folders -> typed input survives
        Snapshot.withMutableSnapshot {
            known = listOf("work/alerts", "work/reviews", "team/release")
            loadHubFolders = true
        }
        rule.waitForIdle()

        rule.onNodeWithText("team/").assertIsDisplayed()
        rule.onNodeWithTag("inbox-move-folder-suggestion-team/release").assertIsDisplayed()
        rule.onNodeWithTag("inbox-move-folder-suggestion-team/oncall").assertIsDisplayed()
        rule.onNodeWithTag("inbox-move-folder-confirm").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(listOf("r1" to InboxFolderMove.Set("team")), repo.movedCalls)
    }

    @Test fun inboxScreenReloadsFoldersWhenContentSourceSwitchesFromOldHubToNewHub() {
        val oldHub = fakeContentSource("hub-old")
        val newHub = fakeContentSource("hub-new")
        val records = sampleRecords(english = true)
        val repo = FakeUiInboxRepo(initialRecords = records, initialFolderState = null).apply {
            snapshot.value = snapshot.value.copy(contentSource = oldHub)
        }

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    InboxScreen(repo, navigator)
                }
            }
        }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag("inbox-folder-bar").fetchSemanticsNodes().isEmpty())

        // Switch pairing on the same singleton repository proxy -> folders reload and appear
        repo.folderState = InboxFolderState(
            enabled = true,
            rules = "Build alerts go to work/alerts",
            folders = listOf(InboxFolder("work/alerts/engine", 1, 1)),
        )
        repo.snapshot.value = repo.snapshot.value.copy(contentSource = newHub)
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-folder-bar").assertIsDisplayed()
    }

    @Test fun oldHubDegradesGracefullyWithoutFolderBar() {
        val repo = FakeUiInboxRepo(
            initialRecords = sampleRecords(english = true),
            initialPrefs = InboxPreferences(folder = "work"),
            initialFolderState = null,
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        InboxScreen(repo, navigator)
                    }
                }
            }
        }
        rule.waitForIdle()

        assertTrue(rule.onAllNodesWithTag("inbox-folder-bar").fetchSemanticsNodes().isEmpty())
        // Stored folder filter does not trap the list on an older hub
        rule.onNodeWithText("Quarterly security reminder").assertIsDisplayed()
    }
}
