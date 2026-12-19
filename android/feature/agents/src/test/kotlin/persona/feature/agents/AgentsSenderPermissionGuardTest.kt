package persona.feature.agents

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.SenderOption
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.generated.VoiceLintHardBlock
import persona.core.contracts.generated.VoiceLintHardBlockCode
import persona.core.contracts.generated.VoiceLintLang
import persona.core.contracts.generated.VoiceLintReport
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubPreferencesSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft

@OptIn(ExperimentalCoroutinesApi::class)
class AgentsSenderPermissionGuardTest {
    private class FakeHubValidationError(
        override val status: Int?,
        override val code: String?,
        message: String,
    ) : RuntimeException(message), HubCodedFailure

    private lateinit var model: AgentsViewModel
    private val senderCard = Interaction(
        id = "ix_sender_1",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "send_message",
        senderOptions = listOf(
            SenderOption(key = "bot:a", label = "Assistant Bot", identity = "bot"),
            SenderOption(key = "user:me", label = "My Account", identity = "user"),
        ),
        defaultSender = "bot:a",
        editableText = "Original outbound draft",
    )
    private val pending = MutableStateFlow(listOf(senderCard))
    private val resolved = mutableListOf<Pair<String, Resolution>>()
    private var resolveHandler: suspend (String, Resolution) -> Unit = { id, res -> resolved += id to res }
    private var refreshCount = 0
    private var refreshHandler: suspend () -> Unit = { refreshCount++ }

    private val preferences = AgentsPreferences(object : DataStore<Preferences> {
        override val data = MutableStateFlow<Preferences>(emptyPreferences())
        override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
            transform(data.value).also { data.value = it }
    }, object : HubPreferences {
        override val preferences = MutableStateFlow(HubPreferencesSnapshot())
        override suspend fun refresh() = Unit
        override suspend fun togglePin(path: String, space: Boolean) = Unit
        override suspend fun toggleMute(path: String, space: Boolean) = Unit
        override suspend fun markSeen(session: SessionKey, version: String) = Unit
    })

    @Before fun setMain() { Dispatchers.setMain(StandardTestDispatcher()) }

    @After fun tearDown() {
        if (::model.isInitialized) model.viewModelScope.cancel()
        Dispatchers.resetMain()
    }

    private fun TestScope.start() {
        model = AgentsViewModel(
            repository = object : SessionsRepository {
                override val sessions = MutableStateFlow(listOf(Session("m1", "s1", state = "needs_input")))
                override val machines = MutableStateFlow(listOf(Machine("m1", online = true)))
                override suspend fun refresh() = Unit
            },
            interactions = object : InteractionCenter {
                override val pending = this@AgentsSenderPermissionGuardTest.pending
                override suspend fun refresh() {
                    refreshHandler()
                }
                override suspend fun resolve(id: String, resolution: Resolution) {
                    resolveHandler(id, resolution)
                }
            },
            connection = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.Online)
                override val events = MutableSharedFlow<ServerEvent>()
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            },
            sender = object : MessageSender {
                override val outbox = MutableStateFlow<List<OutboxMessage>>(emptyList())
                override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            },
            preferences = preferences,
        )
        backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { model.page.collect {} }
        runCurrent()
    }

    @Test fun nonAutoPromotionBlocksAllowWhenDefaultSenderEmptyOrDisabled() = runTest {
        val noDefaultCard = senderCard.copy(
            id = "ix_no_default",
            defaultSender = null,
            senderOptions = listOf(
                SenderOption(key = "bot:a", label = "Assistant Bot", identity = "bot", disabled = true, unavailableReason = "Not in chat"),
                SenderOption(key = "user:me", label = "My Account", identity = "user", disabled = false),
            ),
        )
        pending.value = listOf(noDefaultCard)
        start()
        model.answer(noDefaultCard, AnswerAction.Allow, AnswerDraft())
        runCurrent()
        assertTrue("Non-Auto-Promotion must never auto-promote to personal account", resolved.isEmpty())
        assertEquals(null, model.delivery.value[noDefaultCard.id])

        // Picking the disabled option also stays blocked.
        model.answer(noDefaultCard, AnswerAction.Allow, AnswerDraft(selectedSender = "bot:a"))
        runCurrent()
        assertTrue("Disabled sender option must remain blocked", resolved.isEmpty())

        // Explicitly picking the enabled personal account succeeds and sends selected_sender.
        model.answer(noDefaultCard, AnswerAction.Allow, AnswerDraft(selectedSender = "user:me"))
        runCurrent()
        assertEquals(1, resolved.size)
        assertEquals("user:me", resolved.single().second.selectedSender)
    }

    @Test fun alwaysAllowIsBlockedForSenderOptionsCard() = runTest {
        start()
        model.answer(senderCard, AnswerAction.Always, AnswerDraft(selectedSender = "bot:a"))
        runCurrent()
        assertTrue("Always allow must never be sent when sender_options exist", resolved.isEmpty())
    }

    @Test fun invalidSender400SetsRetryAndLocalizedNotice() = runTest {
        resolveHandler = { _, _ ->
            throw FakeHubValidationError(
                status = 400,
                code = "invalid_sender",
                message = "selected_sender is invalid or unavailable for this card",
            )
        }
        start()
        model.answer(senderCard, AnswerAction.Allow, AnswerDraft(selectedSender = "bot:a"))
        runCurrent()
        assertEquals(RequestDelivery.Retry, model.delivery.value[senderCard.id])
        assertEquals(AgentText(R.string.agents_request_error_sender_invalid), model.notice.value)
        assertNotNull("Inline refusal should be stored for RequestDetail", model.commandInputErrors.value[senderCard.id])
    }

    @Test fun invalidEditedText400SetsRetryAndLocalizedNotice() = runTest {
        resolveHandler = { _, _ ->
            throw FakeHubValidationError(
                status = 400,
                code = "edited_text_invalid",
                message = "edited_text is not supported for this card",
            )
        }
        start()
        model.answer(
            senderCard,
            AnswerAction.Allow,
            AnswerDraft(selectedSender = "bot:a", editedText = "Updated outbound draft"),
        )
        runCurrent()
        assertEquals(RequestDelivery.Retry, model.delivery.value[senderCard.id])
        assertEquals(AgentText(R.string.agents_request_error_edited_text_invalid), model.notice.value)
        assertNotNull(model.commandInputErrors.value[senderCard.id])
    }

    @Test fun denyStripsSelectedSenderAndEditedText() = runTest {
        start()
        model.answer(
            senderCard,
            AnswerAction.Deny,
            AnswerDraft(selectedSender = "user:me", editedText = "Should not be sent", message = "Wrong recipient"),
        )
        runCurrent()
        assertEquals(1, resolved.size)
        val res = resolved.single().second
        assertEquals(false, res.allow)
        assertEquals(null, res.selectedSender)
        assertEquals(null, res.editedText)
        assertEquals("Wrong recipient", res.message)
    }

    @Test fun voiceGateRefusals400And409SetRetryLocalizedNoticeAndInlineError() = runTest {
        val voiceCard = senderCard.copy(
            id = "ix_voice_gate",
            senderOptions = null,
            defaultSender = null,
            lintReport = VoiceLintReport(
                lang = VoiceLintLang.En,
                hardBlocks = listOf(VoiceLintHardBlock(code = VoiceLintHardBlockCode.NEWNUMBER, msg = "New number")),
            ),
        )
        pending.value = listOf(voiceCard)

        // 1) HTTP 400 voice_lint_ack_required -> triggers best-effort interactions.refresh()
        resolveHandler = { _, _ ->
            throw FakeHubValidationError(status = 400, code = "voice_lint_ack_required", message = "ack required")
        }
        start()
        model.answer(voiceCard, AnswerAction.Allow, AnswerDraft(ackHardBlocks = true))
        runCurrent()
        assertEquals(RequestDelivery.Retry, model.delivery.value[voiceCard.id])
        assertEquals(AgentText(R.string.agents_request_error_voice_lint_ack_required), model.notice.value)
        assertNotNull(model.commandInputErrors.value[voiceCard.id])
        assertEquals(1, refreshCount)

        // 2) HTTP 409 approved_text_mismatch -> triggers interactions.refresh() so stale draft/hash updates
        val updatedVoiceCard = voiceCard.copy(editableText = "Refreshed server draft")
        refreshHandler = {
            refreshCount++
            pending.value = listOf(updatedVoiceCard)
        }
        resolveHandler = { _, _ ->
            throw FakeHubValidationError(status = 409, code = "approved_text_mismatch", message = "HTTP 409")
        }
        model.answer(voiceCard, AnswerAction.Allow, AnswerDraft(ackHardBlocks = true))
        runCurrent()
        assertEquals(RequestDelivery.Retry, model.delivery.value[voiceCard.id])
        assertEquals(AgentText(R.string.agents_request_error_approved_text_mismatch), model.notice.value)
        assertEquals(409, model.commandInputErrors.value[voiceCard.id]?.status)
        assertEquals(2, refreshCount)
        assertEquals("Refreshed server draft", pending.value.single().editableText)

        // 3) HTTP 400 invalid_edit_reason -> also refreshes; transient refresh failures stay best-effort
        refreshHandler = {
            refreshCount++
            throw RuntimeException("temporary refresh failure")
        }
        resolveHandler = { _, _ ->
            throw FakeHubValidationError(status = 400, code = "invalid_edit_reason", message = "invalid edit_reason")
        }
        model.answer(updatedVoiceCard, AnswerAction.Allow, AnswerDraft(editedText = "Updated"))
        runCurrent()
        assertEquals(RequestDelivery.Retry, model.delivery.value[voiceCard.id])
        assertEquals(AgentText(R.string.agents_request_error_invalid_edit_reason), model.notice.value)
        assertEquals(3, refreshCount)
    }
}
