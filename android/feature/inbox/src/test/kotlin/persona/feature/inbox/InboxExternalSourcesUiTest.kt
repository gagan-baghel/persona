package persona.feature.inbox

import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.InboxEventFields
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalPolicyOrigin
import persona.core.contracts.api.ExternalPolicyProvenance
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.InboxEntry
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

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1800dp-xhdpi")
class InboxExternalSourcesUiTest {
    @get:Rule val rule = createComposeRule()

    private fun textInput(tag: String) =
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag(tag)), useUnmergedTree = true)

    private class FakeInboxRepo(records: List<InboxRecord>) : InboxRepository {
        override val snapshot = MutableStateFlow(InboxSnapshot(records = records))
        override val entries = MutableStateFlow<List<InboxEntry>>(emptyList())
        override val preferences = MutableStateFlow(InboxPreferences())
        override suspend fun savePreferences(value: InboxPreferences) = Unit
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation(feedId, emptyList()))
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File) = ""
    }

    private class FakeApi(private val managerTag: String? = null) : ExternalSourcesApi {
        val saved = mutableListOf<Pair<String?, ExternalBindingInput>>()

        override fun forManager(manager: String?): ExternalSourcesApi = object : ExternalSourcesApi by this {
            override suspend fun saveBinding(input: ExternalBindingInput, id: String?): ExternalBinding {
                saved.add(manager to input)
                return ExternalBinding("b-new", input.externalRef, input.targetKind, input.targetId, input.policy)
            }
        }

        override suspend fun listBindings(targetKind: String?, targetId: String?, provider: String?, externalRef: ExternalRef?) = emptyList<ExternalBinding>()
        override suspend fun saveBinding(input: ExternalBindingInput, id: String?): ExternalBinding {
            saved.add(managerTag to input)
            return ExternalBinding("b-new", input.externalRef, input.targetKind, input.targetId, input.policy)
        }
        override suspend fun deleteBinding(id: String) = Unit
        override suspend fun lookupBindings(externalRef: ExternalRef) = ExternalBindingLookup(path = listOf(externalRef))
        override suspend fun bindingSummary(provider: String?, channel: String?, range: ExternalSummaryRange, window: ExternalSummaryWindow?) = ExternalBindingSummary()
        override suspend fun readPolicy(externalRef: ExternalRef) = ExternalScopedPolicy(externalRef)
        override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) = ExternalPolicyBatchReadResponse()
        override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) = ExternalScopedPolicy(externalRef, policy)
        override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) = ExternalEffectivePolicy(
            externalRef = externalRef,
            policy = ExternalPolicy(mode = "digest", digestIntervalMinutes = 60, actionRole = "fyi"),
            provenance = ExternalPolicyProvenance(mode = ExternalPolicyOrigin("channel")),
        )
        override suspend fun directions() = listOf(ExternalDirectionInfo("dir-launch", name = "Product launch"))
        override suspend fun todos() = listOf(ExternalTodoInfo("todo-1", title = "Review checklist"))
    }

    @Test fun inboxMenuConnectsExternalPathWithManagerScopeAndSelectedLevel() {
        val itemRef = ExternalRef("lark", "2", ExternalNode("chat", "oc_launch"), ExternalNode("thread", "topic/42"))
        val record = InboxRecord(
            item = InboxItem("item-1", account = "2", kind = "mention", title = "Launch topic", where = "Launch group"),
            source = "lark",
            event = InboxEventFields(where = "Launch group", externalPath = listOf(itemRef)),
            manager = "m-work",
        )
        val repo = FakeInboxRepo(listOf(record))
        val api = FakeApi()

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InboxSameMatterMenu(repository = repo, record = record, onLinked = {}, externalSources = api)
            }
        }
        rule.waitForIdle()

        // Open More menu -> Connect source to direction or to-do
        rule.onNodeWithContentDescription("More").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Connect source to direction or to-do").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("inbox-binding-editor").assertExists()
        // Downgrade scope to Entire chat
        rule.onNodeWithText("Entire chat").performClick()
        rule.waitForIdle()

        // Choose Product launch direction
        rule.onNodeWithTag("inbox-binding-target-picker").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Product launch").performClick()
        rule.waitForIdle()

        // Invalid interval blocks Save; clearing / choosing realtime allows Save
        textInput("inbox-binding-interval").performTextInput("999999")
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-binding-error").assertExists()
        rule.onNodeWithTag("inbox-binding-save").assertIsNotEnabled()

        rule.onNodeWithText("Send immediately").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-binding-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.saved.size)
        val (manager, input) = api.saved.single()
        assertEquals("m-work", manager)
        assertEquals(ExternalRef("lark", "2", ExternalNode("chat", "oc_launch")), input.externalRef)
        assertEquals("direction", input.targetKind)
        assertEquals("dir-launch", input.targetId)
        assertEquals("realtime", input.policy.mode)
    }

    @Test fun inboxMenuOmitsConnectActionWhenRecordHasNoExternalPath() {
        val record = InboxRecord(
            item = InboxItem("item-plain", account = "2", kind = "dm", title = "Plain DM"),
            source = "lark",
        )
        val repo = FakeInboxRepo(listOf(record))
        val api = FakeApi()

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InboxSameMatterMenu(repository = repo, record = record, onLinked = {}, externalSources = api)
            }
        }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("More").performClick()
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Connect source to direction or to-do").fetchSemanticsNodes().size)
    }
}
