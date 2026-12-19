package persona.feature.inbox.collab

import android.content.Context
import android.graphics.Bitmap
import androidx.annotation.StringRes
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.unit.Density
import androidx.lifecycle.SavedStateHandle
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.io.IOException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.emptyFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.contracts.SessionKey
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.api.*
import persona.core.contracts.generated.*
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalWindowLayout
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.WindowLayout
import persona.core.designsystem.resolve
import persona.core.moduleapi.LocalUIPlacementState
import persona.feature.inbox.R

/** Real pages and model, synthetic Hub. The local PNGs are for review and contain no device data. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class CollabShotsTest {
    @get:Rule val rule = createComposeRule()
    private val hub = SampleHub()
    private val placement = MutableStateFlow(collabPlacement(UIPlacementVisibility.Pinned))
    private var prefix = ""

    private fun words(@StringRes id: Int, vararg args: Any) = ApplicationProvider.getApplicationContext<Context>().getString(id, *args)

    private fun capture(name: String, dialog: Boolean = false) {
        rule.waitForIdle()
        val node = if (dialog) {
            val window = listOf(isDialog(), isPopup()).first { rule.onAllNodes(it).fetchSemanticsNodes().isNotEmpty() }
            rule.onAllNodes(window).onLast()
        } else rule.onNode(hasTestTag("collab-groups") or hasTestTag("collab-thread"))
        val image = node.captureToImage().asAndroidBitmap()
        val background = image.getPixel(1, 1)
        var different = 0
        for (y in 0 until image.height step 7) for (x in 0 until image.width step 7) {
            if (image.getPixel(x, y) != background) different++
        }
        assertTrue("Empty collaboration capture: $name", different > 100)
        val out = File(System.getProperty("persona.shots") ?: System.getenv("PERSONA_COLLAB_SHOTS") ?: "build/collab-shots")
        out.mkdirs()
        File(out, "collab-$prefix$name.png").outputStream().use { assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    @Test fun createAndSend() = exerciseEditor("", AppStyle.Glass, dark = false)

    @Config(sdk = [35], qualifiers = "ja-w400dp-h900dp-xhdpi")
    @Test fun createAndSendInJapanese() = exerciseEditor("ja-dark-", AppStyle.Board, dark = true)

    @Config(sdk = [35], qualifiers = "zh-w360dp-h800dp-xhdpi")
    @Test fun largeChineseEditors() = exerciseEditor("zh-light-large-", AppStyle.Glass, dark = false, scale = 2f)

    @Test fun largeEnglishEditors() = exerciseEditor("en-dark-large-", AppStyle.Brief, dark = true, scale = 2f)

    private fun SemanticsNodeInteraction.checkTouchTarget() =
        assertWidthIsAtLeast(Tokens.MinTouch.android).assertHeightIsAtLeast(Tokens.MinTouch.android)

    private fun exerciseEditor(label: String, style: AppStyle, dark: Boolean, scale: Float = 1f) {
        prefix = label
        if (scale > 1f) {
            hub.laptop = hub.laptop.copy(
                title = "Sync model for offline edits and recovery after a connection drops",
                machineName = "Design studio laptop with a deliberately long display name",
            )
        }
        var group by mutableStateOf<GroupID?>(null)
        rule.setContent {
            CompositionLocalProvider(
                LocalUIPlacementState provides placement,
                LocalDensity provides Density(LocalDensity.current.density, scale),
            ) {
                PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                    key(group) {
                        val model = remember { hub.model(group) }
                        val state by model.state.collectAsState()
                        LaunchedEffect(model) { model.observe() }
                        if (group == null) CollabGroupsScreen(model, state, back = {}, open = { group = it })
                        else CollabThreadScreen(model, state, back = { group = null })
                    }
                }
            }
        }
        val create = words(R.string.inbox_collab_new)
        rule.onNodeWithText(words(R.string.inbox_collab_setting_off)).assertIsDisplayed()
        rule.onNodeWithContentDescription(create).assertDoesNotExist()
        capture("off")
        rule.onNodeWithText(words(R.string.inbox_collab_setting)).performClick()
        rule.onNodeWithText(words(R.string.inbox_collab_enable_effect)).assertIsDisplayed()
        assertFalse(hub.enabled)
        rule.onNodeWithText(words(R.string.inbox_collab_enable)).performClick()
        settle()
        capture("enabled")
        rule.onNodeWithContentDescription(create).checkTouchTarget().performClick()
        val submit = rule.onNodeWithTag("collab-create-submit")
        submit.assertIsNotEnabled()
        field("name").performTextInput("Offline review")
        field("topic").performTextInput("How should we handle retries?")
        choose(NewGroupSeat.Architect, hub.laptop)
        rule.onNodeWithText(words(NewGroupSeat.Implementer.label)).performScrollTo().performClick()
        rule.onNodeWithText(hub.laptop.title).assertIsNotEnabled()
        rule.onAllNodes(hasScrollToNodeAction() and hasAnyAncestor(isDialog() or isPopup())).onLast()
            .performScrollToNode(hasText(hub.offline.title))
        rule.onNodeWithText(hub.offline.title).assertIsNotEnabled()
        capture("choose-agent", dialog = true)
        rule.onNodeWithText(hub.desktop.title).performScrollTo().performClick()
        choose(NewGroupSeat.Reviewer, hub.chat)
        submit.performScrollTo().checkTouchTarget().assertIsEnabled()
        capture("new-group", dialog = true)
        submit.performClick()
        settle()
        val input = requireNotNull(hub.created)
        assertEquals(listOf("a", "b"), input.members.mapNotNull { it.binding.agentRef?.machine?.raw })
        assertEquals("notes", input.members.last().binding.conversationId?.raw)
        rule.onNodeWithText(words(R.string.inbox_collab_chat_empty)).assertIsDisplayed()
        capture("new-thread")
        rule.onNodeWithContentDescription(words(R.string.inbox_collab_members)).checkTouchTarget().performClick()
        rule.onNodeWithText(words(R.string.inbox_collab_chat_you)).assertIsDisplayed()
        capture("members", dialog = true)
        rule.onNodeWithText(words(R.string.inbox_collab_chat_done)).performClick()
        rule.onNodeWithContentDescription(words(R.string.inbox_collab_chat_mention)).checkTouchTarget().performClick()
        for (id in listOf("architect", "implementer")) {
            rule.onNodeWithText(words(R.string.inbox_collab_chat_handle, id)).performScrollTo().performClick()
        }
        capture("mention-members", dialog = true)
        rule.onNodeWithText(words(R.string.inbox_collab_chat_done)).performClick()
        val prompt = "Check the retry plan."
        rule.onNode(hasSetTextAction()).performTextInput(prompt)
        val send = words(persona.core.designsystem.R.string.designsystem_send)
        rule.onNodeWithContentDescription(send).checkTouchTarget().performClick()
        settle()
        rule.onNodeWithText(words(R.string.inbox_collab_send_unconfirmed)).assertExists()
        rule.onNode(hasSetTextAction()).assertTextEquals(prompt)
        capture("retry")
        rule.onNodeWithContentDescription(send).performClick()
        settle()
        val first = hub.attempts.first()
        assertEquals(listOf(first, first), hub.attempts)
        assertTrue(first.clientId.isNotBlank())
        assertEquals(listOf("architect", "implementer"), first.mentions.orEmpty().map { it.userId })
        rule.onNodeWithText("@architect @implementer $prompt").assertIsDisplayed()
        capture("sent")

        rule.onNodeWithContentDescription(words(R.string.inbox_collab_roundtable)).performClick()
        val start = rule.onNodeWithText(words(R.string.inbox_collab_start)).performScrollTo().assertIsEnabled()
        capture("roundtable", dialog = true)
        start.performClick()
        settle()
        val stop = words(R.string.inbox_collab_stop)
        rule.onNodeWithContentDescription(stop).checkTouchTarget().assertIsEnabled()
        rule.onNodeWithText(words(R.string.inbox_collab_feedback_hint)).assertIsDisplayed()
        rule.onNodeWithText(words(R.string.inbox_collab_chat_hint)).assertDoesNotExist()
        capture("feedback")
        rule.onNodeWithContentDescription(stop).performClick()
        assertEquals(0, hub.stopCount)
        rule.onNodeWithText(stop).performClick()
        settle()
        assertEquals(1, hub.stopCount)
        rule.onNodeWithContentDescription(words(R.string.inbox_collab_roundtable)).assertIsEnabled()
    }

    private fun field(key: String) =
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("collab-create-$key")), useUnmergedTree = true)

    private fun choose(seat: NewGroupSeat, row: CollabCandidate) {
        rule.onNodeWithText(words(seat.label)).performScrollTo().performClick()
        rule.onNodeWithText(row.title).performScrollTo().performClick()
    }

    private fun settle() {
        rule.mainClock.advanceTimeBy(500) // Let the model's coalesced refresh consume the write.
        rule.waitForIdle()
    }

    @Test fun recheckingAccessKeepsTheEditorButBlocksSubmission() {
        val model = hub.model(null)
        val ready = CollabState(CollabSettings(true, true), hub.source, loading = false)
        var state by mutableStateOf(ready)
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides placement) {
                PersonaTheme(reduceMotion = true) {
                    CollabGroupsScreen(model, state, back = {}, open = {})
                }
            }
        }
        rule.onNodeWithContentDescription(words(R.string.inbox_collab_new)).performClick()
        field("name").performTextInput("Review")
        choose(NewGroupSeat.Architect, hub.laptop)
        val submit = rule.onNodeWithTag("collab-create-submit")
        submit.performScrollTo().assertIsEnabled()
        rule.runOnIdle { state = ready.copy(verifyingSource = true) }
        submit.assertIsNotEnabled()
        field("topic").performTextInput("Review the plan")
        field("name").assertTextEquals("Review")
        rule.onNodeWithText(words(persona.core.designsystem.R.string.designsystem_cancel)).assertIsEnabled()
        rule.runOnIdle { state = ready }
        field("topic").assertTextEquals("Review the plan")
        submit.performScrollTo().assertIsEnabled()
    }

    @Test fun updateRequiredDistinguishesThePhoneFromTheHub() {
        val model = hub.model(null)
        hub.compatibility.value = HubCompat.AppTooOld
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                val state by model.state.collectAsState()
                LaunchedEffect(model) { model.observe() }
                CollabGroupsScreen(model, state, back = {}, open = {})
            }
        }
        val context = ApplicationProvider.getApplicationContext<Context>()
        fun verify(notice: HubNotice) {
            rule.onNodeWithText(HubNotice.text(notice).resolve(context)).assertIsDisplayed()
            rule.onNodeWithText(words(R.string.inbox_collab_retry)).assertDoesNotExist()
            rule.onNodeWithText(words(R.string.inbox_collab_setting)).assertDoesNotExist()
        }
        verify(HubNotice.AppTooOld)
        capture("update-app")
        rule.runOnIdle { hub.compatibility.value = HubCompat.HubTooOld }
        verify(HubNotice.HubTooOld)
        capture("update-hub")
        rule.runOnIdle { hub.compatibility.value = HubCompat.Ok }
        rule.onNodeWithText(words(R.string.inbox_collab_setting_off)).assertIsDisplayed()
    }

    @Test fun groupAvailability() {
        placement.value = UIPlacementEditorState()
        val model = hub.model(null)
        var state by mutableStateOf(CollabState(loading = false, problem = CollabProblem.Unsupported))
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides placement) {
                PersonaTheme(style = AppStyle.Brief, darkTheme = true, reduceMotion = true) {
                    CollabGroupsScreen(model, state, back = {}, open = {})
                }
            }
        }
        val create = words(R.string.inbox_collab_new)
        rule.onNodeWithText(words(R.string.inbox_collab_unsupported)).assertIsDisplayed()
        rule.onNodeWithContentDescription(create).assertDoesNotExist()
        capture("unsupported")
        rule.runOnIdle { state = CollabState(CollabSettings(true, false), hub.source, hub.groups, loading = false) }
        rule.onNodeWithText(words(R.string.inbox_collab_setting)).assertIsNotEnabled()
        rule.onNodeWithContentDescription(create).assertDoesNotExist()
        capture("read-only")
        rule.runOnIdle { state = state.copy(settings = CollabSettings(true, true), groups = emptyList()) }
        rule.onNodeWithText(words(R.string.inbox_collab_empty)).assertIsDisplayed()
        rule.onNodeWithContentDescription(create).assertDoesNotExist()
        rule.runOnIdle { placement.value = collabPlacement(UIPlacementVisibility.Pinned) }
        rule.onNodeWithContentDescription(create).assertIsEnabled()
        capture("empty")
    }

    @Test fun aReadFailureDoesNotMaskSendingOrAnActiveTurn() {
        val room = hub.activeThread()
        val idle = CollabState(CollabSettings(true, true), hub.source, detail = room.copy(activeRun = null),
            draft = "Check the response", loading = false, readFailed = true)
        var state by mutableStateOf(idle)
        val model = hub.model(room.group.id)
        rule.setContent {
            PersonaTheme(reduceMotion = true) { CollabThreadScreen(model, state, back = {}) }
        }
        val warning = words(R.string.inbox_collab_read_failed)
        val readOnly = words(R.string.inbox_collab_read_only)
        rule.onNodeWithText(warning).assertIsDisplayed()
        rule.onNodeWithContentDescription(words(persona.core.designsystem.R.string.designsystem_send)).assertIsEnabled()
        capture("read-receipt-failed")
        rule.runOnIdle { state = idle.copy(action = CollabAction.Send) }
        rule.onNodeWithText(words(R.string.inbox_collab_sending)).assertIsDisplayed()
        rule.onNodeWithText(warning).assertDoesNotExist()
        rule.runOnIdle { state = idle.copy(detail = room) }
        rule.onNodeWithText(words(R.string.inbox_collab_turn, room.members.last().displayName)).assertIsDisplayed()
        rule.runOnIdle { state = idle.copy(verifyingSource = true, source = null) }
        rule.onNodeWithText(readOnly).assertDoesNotExist()
        rule.runOnIdle { state = idle }
        rule.onNodeWithText(warning).assertIsDisplayed()
        rule.onNodeWithContentDescription(words(R.string.inbox_collab_refresh)).checkTouchTarget().assertIsEnabled()
    }

    @Test fun completedStopWithoutAReplyIsOnlyAStatusUpdate() {
        val room = hub.activeThread()
        val run = requireNotNull(room.activeRun).copy(
            status = GroupRunStatus.Stopped, stopReason = RunStopReason.Completed, activeTurn = null,
        )
        val note = room.messages.first().copy(runId = run.id)
        val status = note.copy(id = GroupMessageID("system"), position = 3, kind = GroupMessageKind.System,
            senderId = ParticipantID("system"), senderName = "", text = "Run halted by guardrail: completed")
        val detail = room.copy(messages = listOf(note, status), runs = listOf(run), activeRun = null)
        val reply = room.messages.last().copy(runId = run.id, turnId = GroupTurnID("turn"))
        val state = CollabState(CollabSettings(true, true), hub.source, detail = detail, loading = false)
        var page by mutableStateOf(state)
        val model = hub.model(detail.group.id)
        rule.setContent {
            PersonaTheme(reduceMotion = true) { CollabThreadScreen(model, page, back = {}) }
        }
        val notice = words(R.string.inbox_collab_chat_unconfirmed)
        rule.onNodeWithText(status.text).assertIsDisplayed()
        rule.onNodeWithText(notice).assertIsDisplayed()
        capture("stopped-without-reply")
        rule.runOnIdle { page = state.copy(detail = detail.copy(messages = listOf(note, reply, status))) }
        rule.onNodeWithText(reply.text).assertIsDisplayed()
        rule.onNodeWithText(notice).assertDoesNotExist()
    }

    @Test fun phoneThemes() = pages("en", AppStyle.entries, listOf(false, true))

    @Config(sdk = [35], qualifiers = "zh-w320dp-h740dp-xhdpi")
    @Test fun narrowChinese() = pages("zh-narrow", listOf(AppStyle.Glass), listOf(false), scale = 2f)

    @Config(sdk = [35], qualifiers = "ja-w360dp-h800dp-xhdpi")
    @Test fun narrowJapanese() = pages("ja-narrow", listOf(AppStyle.Brief), listOf(true), scale = 2f)

    @Config(sdk = [35], qualifiers = "en-w840dp-h1000dp-hdpi")
    @Test fun tablet() = pages("en-tablet", listOf(AppStyle.Board), listOf(false), tablet = true)

    private fun pages(label: String, styles: List<AppStyle>, modes: List<Boolean>, scale: Float = 1f, tablet: Boolean = false) {
        var appearance by mutableStateOf(styles.first())
        var night by mutableStateOf(modes.first())
        var thread by mutableStateOf(false)
        val ready = CollabState(CollabSettings(true, true), hub.source, groups = hub.groups, loading = false)
        val active = hub.activeThread()
        val state = ready.copy(detail = active, selected = listOf(hub.reviewerId), draft = "Check the test plan.")
        rule.setContent {
            CompositionLocalProvider(
                LocalDensity provides Density(LocalDensity.current.density, scale),
                LocalUIPlacementState provides placement,
                LocalWindowLayout provides WindowLayout(expanded = tablet, regular = tablet),
            ) {
                PersonaTheme(style = appearance, darkTheme = night, reduceMotion = true) {
                    key(appearance, night, thread) {
                        val model = remember { hub.model(if (thread) active.group.id else null) }
                        if (thread) CollabThreadScreen(model, state, back = {})
                        else CollabGroupsScreen(model, ready, back = {}, open = {
                            assertEquals(active.group.id, it)
                            thread = true
                        })
                    }
                }
            }
        }
        for (style in styles) for (dark in modes) {
            rule.runOnIdle { appearance = style; night = dark; thread = false }
            val suffix = "$label-${style.key}-${if (dark) "dark" else "light"}"
            rule.onNodeWithText(words(R.string.inbox_collab_setting)).assertIsDisplayed()
            capture("groups-$suffix")
            rule.onNodeWithText(hub.groups.first().name).performClick()
            rule.onNodeWithContentDescription(words(R.string.inbox_collab_stop)).assertIsDisplayed()
            rule.onNodeWithText(active.messages.last().text).assertIsDisplayed()
            rule.onNodeWithContentDescription(words(R.string.inbox_collab_chat_remove, active.members.last().displayName)).assertIsDisplayed()
            capture("thread-$suffix")
        }
    }

    private class SampleHub : CollabTransport, CollabCandidates {
        var laptop = CollabCandidate(SessionKey("a", "same"), "Sync model", "Laptop", persona = false, available = true)
        val desktop = CollabCandidate(SessionKey("b", "same"), "Android client", "Desktop", persona = false, available = true)
        val chat = CollabCandidate(SessionKey("a", "notes"), "Test strategy", "Laptop", persona = true, available = true)
        val offline = CollabCandidate(SessionKey("c", "paused"), "Release notes", "Studio", persona = false, available = false)
        val reviewerId = NewGroupSeat.Reviewer.id
        val source = ExtensionMessagingSource("collab", "collab", capabilities = listOf("mentions", "send", "read"))
        val groups = listOf(
            ExtensionMessagingConversation("review", "Release review", unread = 3, preview = "Keep the same request ID.", updatedAt = "2026-01-02T08:30:00Z"),
            ExtensionMessagingConversation("sync", "Offline sync and recovery across your computers", preview = "Waiting for the last check."),
            ExtensionMessagingConversation("notes", "Design notes"),
        )
        private val owner = GroupMember(participantId = ParticipantID("owner"), displayName = "Owner",
            kind = ParticipantKind.Human, role = GroupMemberRole.Owner)
        private lateinit var room: CollabDetail
        val compatibility = MutableStateFlow(HubCompat.Ok)
        var enabled = false
        var created: CollabCreate? = null
        val attempts = mutableListOf<ExtensionMessagingOutgoing>()
        var stopCount = 0

        fun model(id: GroupID?) = CollabModel(
            CollabWorkspace(HubScope("example", "phone"), "assistant", 1L, this, this, emptyFlow(), compatibility,
                computerName = { key -> listOf(laptop, desktop).find { it.key.machineId == key }?.machineName }) { true },
            id, SavedStateHandle(),
        )

        override suspend fun list(query: String) = listOf(chat, laptop, desktop, offline)
        override suspend fun settings() = CollabSettings(enabled, writable = true)
        override suspend fun setEnabled(enabled: Boolean): CollabSettings {
            this.enabled = enabled
            return settings()
        }
        override suspend fun sources() = ExtensionMessagingSources(listOf(source))
        override suspend fun conversations(cursor: String?) = ExtensionMessagingConversationPage(conversations = groups)
        override suspend fun create(input: CollabCreate): CollabDetail {
            created = input
            val members = input.members.map { GroupMember(participantId = it.participantId, displayName = it.displayName,
                kind = it.kind, role = it.role, binding = it.binding) }
            room = CollabDetail(CollabGroup(GroupID("created"), input.name, input.topic), listOf(owner) + members, emptyList())
            return room
        }
        override suspend fun detail(group: GroupID) = room
        override suspend fun send(group: GroupID, message: ExtensionMessagingOutgoing): ExtensionMessagingSendReceipt {
            attempts += message
            if (attempts.size == 1) throw IOException()
            val row = row(1, owner, message.text).copy(clientId = ClientMsgID(message.clientId))
            room = room.copy(messages = listOf(row))
            return ExtensionMessagingSendReceipt(row.id.raw)
        }
        override suspend fun markRead(group: GroupID, position: Long) = Unit
        override suspend fun roundtable(group: GroupID, topic: String): GroupRun {
            val run = GroupRun(GroupRunID("round"), group, topic, GroupRunStatus.Running, RoundtablePhase.FeedbackWindow)
            room = room.copy(activeRun = run)
            return run
        }
        override suspend fun stop(group: GroupID, run: GroupRunID): GroupRun {
            val active = requireNotNull(room.activeRun)
            assertEquals(active.id, run)
            stopCount++
            room = room.copy(activeRun = null)
            return active.copy(status = GroupRunStatus.Stopped)
        }

        private fun row(position: Long, sender: GroupMember, text: String) = GroupMessage(
            id = GroupMessageID("message-$position"), position = position, senderId = sender.participantId,
            senderName = sender.displayName, senderKind = sender.kind, text = text, kind = GroupMessageKind.Statement,
            createdAt = "2026-01-02T08:3${position}:00Z",
        )

        fun activeThread(): CollabDetail {
            val chair = GroupMember(participantId = NewGroupSeat.Architect.id, displayName = "Architect — Sync model",
                kind = ParticipantKind.CodingAgent, role = GroupMemberRole.Chair)
            val reviewer = GroupMember(participantId = reviewerId, displayName = "Reviewer — Test strategy",
                kind = ParticipantKind.PersonaAgent, role = GroupMemberRole.Reviewer)
            val group = CollabGroup(GroupID(groups.first().id), groups.first().name, "How should we handle retries?")
            return CollabDetail(group, listOf(owner, chair, reviewer), listOf(
                row(1, owner, "@architect @reviewer What happens when the phone loses its connection?"),
                row(2, chair, "Keep the same request ID. After reconnecting, check the group before resending the draft."),
            ), activeRun = GroupRun(GroupRunID("active"), group.id, status = GroupRunStatus.Running,
                activeTurn = TurnPermit(speakerId = reviewer.participantId)))
        }
    }
}
