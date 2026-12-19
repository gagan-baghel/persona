package persona.feature.chat

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import persona.core.contracts.CompactBoundary
import persona.core.contracts.ImagePayload
import persona.core.contracts.Injected
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionCompaction
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.AssistantRefused
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.domain.lines.CONTEXT_TOO_LONG_CODE
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.IMAGE_LIMIT_CODE
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.chatLines
import java.util.Base64

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "en")
class CompactResendTest {
    private val key = SessionKey("box", "s1")

    private fun baseSession(
        status: String = "idle",
        state: String = status,
        assistant: Boolean = false,
        agent: String? = null,
        sourceKind: String? = null,
        sourceInstanceId: String? = null,
        host: String? = null,
        paneId: String? = null,
        capabilities: SessionCapabilities? = null,
        compaction: SessionCompaction? = null,
        turnErrorCode: String? = null,
    ) = Session(
        machineId = "box",
        sessionId = "s1",
        title = "Test",
        cwd = "/code",
        status = status,
        state = state,
        assistant = assistant,
        agent = agent,
        sourceKind = sourceKind,
        sourceInstanceId = sourceInstanceId,
        host = host,
        paneId = paneId,
        capabilities = capabilities,
        compaction = compaction,
        turnErrorCode = turnErrorCode,
    )

    private fun msg(
        id: String,
        seq: Int,
        role: String,
        text: String,
        kind: String = "text",
        clientMsgId: String? = null,
        fullSize: Int? = null,
        image: ImagePayload? = null,
        injected: Injected? = null,
        compact: CompactBoundary? = null,
        isError: Boolean? = null,
    ) = Item(
        id = id,
        seq = seq,
        role = role,
        kind = kind,
        text = text,
        ts = "2026-12-07T12:00:00Z",
        clientMsgId = clientMsgId,
        fullSize = fullSize,
        image = image,
        injected = injected,
        compact = compact,
        isError = isError,
    )

    @Test fun eligibilityMatrixMatchesWebAssistantRules() {
        val assistantSession = baseSession(assistant = true)
        assertEquals(
            CompactResendSupport(true, CompactResendMode.Assistant),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = false)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, hasAssistantManagement = false)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, blocked = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, offline = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, routed = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, working = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, outgoing = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(assistantSession, CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true, stopped = true)),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(
                baseSession(assistant = true, sourceKind = "runtime", capabilities = SessionCapabilities(send = false)),
                CompactResendOptions(assistant = true, hubSupportsAssistantCompact = true),
            ),
        )
    }

    @Test fun eligibilityMatrixMatchesWebAgentRules() {
        // Supported live Claude Code terminal and Antigravity sessions (terminal + CLI companion).
        assertEquals(
            CompactResendSupport(true, CompactResendMode.ClaudeTerminal),
            compactResendSupport(baseSession(status = "idle"), CompactResendOptions()),
        )
        assertEquals(
            CompactResendSupport(true, CompactResendMode.ClaudeTerminal),
            compactResendSupport(baseSession(status = "done", agent = "claude"), CompactResendOptions()),
        )
        assertEquals(
            CompactResendSupport(true, CompactResendMode.Agy),
            compactResendSupport(baseSession(status = "idle", agent = "agy"), CompactResendOptions()),
        )
        assertEquals(
            CompactResendSupport(true, CompactResendMode.Agy),
            compactResendSupport(
                baseSession(status = "done", agent = "agy", sourceKind = "runtime", sourceInstanceId = "agy", capabilities = SessionCapabilities(send = true)),
                CompactResendOptions(),
            ),
        )
        // Unsupported engines, hosts, runtimes, and states must not offer a broken action.
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(agent = "codex"), CompactResendOptions()))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(sourceKind = "runtime", capabilities = SessionCapabilities(send = true)), CompactResendOptions()))
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(
                baseSession(agent = "antigravity-desktop", sourceKind = "runtime", sourceInstanceId = "antigravity-desktop", capabilities = SessionCapabilities(send = true)),
                CompactResendOptions(),
            ),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(
                baseSession(agent = "agy", sourceKind = "runtime", host = "paseo", capabilities = SessionCapabilities(send = true)),
                CompactResendOptions(),
            ),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(
                baseSession(agent = "agy", sourceKind = "runtime", host = "orca", capabilities = SessionCapabilities(send = true)),
                CompactResendOptions(),
            ),
        )
        assertEquals(
            CompactResendSupport(false, null),
            compactResendSupport(
                baseSession(agent = "agy", sourceKind = "runtime", capabilities = SessionCapabilities(send = false)),
                CompactResendOptions(),
            ),
        )
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(host = "botmux"), CompactResendOptions()))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(paneId = "botmux:topic-1"), CompactResendOptions()))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(status = "offline"), CompactResendOptions()))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(status = "blocked", state = "needs_you"), CompactResendOptions()))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(status = "working"), CompactResendOptions()))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(status = "idle"), CompactResendOptions(composerDisabled = true)))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(status = "idle"), CompactResendOptions(offline = true)))
        assertEquals(CompactResendSupport(false, null), compactResendSupport(baseSession(status = "idle"), CompactResendOptions(stopped = true)))
    }

    @Test fun failedTurnDiscoverySkipsBareRetriesAndInternalCompactsButKeepsUserSlashCommands() = runTest {
        val err = "Request too large (max 32MB). Accumulated images and attachments pushed the request over the limit."

        // Bare "Continue" retry skipped -> recovers original user prompt.
        val retryItems = listOf(
            msg("u1", 1, "user", "Compare these two screenshots"),
            msg("e1", 2, "assistant", err),
            msg("u2", 3, "user", "Continue"),
            msg("e2", 4, "assistant", err),
        )
        val retryLines = chatLines(retryItems.map(::LineItem)).lines
        val retryTail = retryLines.last() as ChatLine.ApiError
        val retryCandidate = failedTurnToResend(retryLines, retryItems, retryTail.id)
        assertTrue(canResendFailedTurn(retryCandidate))
        val retryPayload = resolveFailedTurnPayload(retryCandidate, key, { _, _ -> "" }, { _, _ -> null })
        assertEquals(ResolvedPayload.Ready(OutgoingPayload("Compare these two screenshots")), retryPayload)

        // Internal `/compact` skipped by clientMsgId.
        val internalItems = listOf(
            msg("u1", 1, "user", "Compare these two screenshots"),
            msg("e1", 2, "assistant", err),
            msg("u2", 3, "user", "/compact", clientMsgId = "internal-compact-1"),
            msg("e2", 4, "assistant", err),
        )
        val internalLines = chatLines(internalItems.map(::LineItem)).lines
        val internalTail = internalLines.last() as ChatLine.ApiError
        val internalCandidate = failedTurnToResend(
            internalLines, internalItems, internalTail.id, internalCompactIds = setOf("internal-compact-1"),
        )
        assertEquals(
            ResolvedPayload.Ready(OutgoingPayload("Compare these two screenshots")),
            resolveFailedTurnPayload(internalCandidate, key, { _, _ -> "" }, { _, _ -> null }),
        )

        // Legitimate user slash commands (including manual `/compact`, `/clear`, `/review`) are preserved.
        for (cmd in listOf("/clear", "/review", "/compact")) {
            val cmdItems = listOf(
                msg("u0", 1, "user", "Older unrelated prompt"),
                msg("a0", 2, "assistant", "Done."),
                msg("u1", 3, "user", cmd, clientMsgId = "user-cmd"),
                msg("e1", 4, "assistant", err),
            )
            val cmdLines = chatLines(cmdItems.map(::LineItem)).lines
            val cmdTail = cmdLines.last() as ChatLine.ApiError
            val cand = failedTurnToResend(cmdLines, cmdItems, cmdTail.id, internalCompactIds = setOf("other-internal"))
            assertTrue(canResendFailedTurn(cand))
            assertEquals(
                ResolvedPayload.Ready(OutgoingPayload(cmd)),
                resolveFailedTurnPayload(cand, key, { _, _ -> "" }, { _, _ -> null }),
            )
        }

        // Injected message stops traversal instead of walking into earlier history.
        val injectedItems = listOf(
            msg("u0", 1, "user", "Old user prompt"),
            msg("a0", 2, "assistant", "Done."),
            msg("u1", 3, "user", "Scheduled patrol", injected = Injected(kind = "followup", state = "daily", line = "Scheduled patrol")),
            msg("e1", 4, "assistant", err),
        )
        val injectedLines = chatLines(injectedItems.map(::LineItem)).lines
        val injectedTail = injectedLines.last() as ChatLine.ApiError
        val injectedCandidate = failedTurnToResend(injectedLines, injectedItems, injectedTail.id)
        assertNull(injectedCandidate)
        assertFalse(canResendFailedTurn(injectedCandidate))
    }

    @Test fun payloadRecoveryPreservesRichTextInlineAndLazyImagesAndRefusesLostAttachments() = runTest {
        val err = "Request too large (max 32MB)."
        val rawRich = listOf(
            "<persona-context>\nrealtime hub snapshot\n</persona-context>",
            "<persona-context kind=\"edit\" title=\"Spec\" url=\"https://example.com/spec\">quoted line</persona-context>",
            "<persona-file kind=\"file\" path=\"/tmp/report.pdf\" name=\"report.pdf\"/>",
            "<attached_images>\n/tmp/photo1.png\n</attached_images>",
            "[Image #1] Check this diff",
        ).joinToString("\n")
        val items = listOf(
            msg("u1#0", 1, "user", rawRich),
            msg("u1#1", 1, "user", "", kind = "image", image = ImagePayload(mime = "image/png", data = "QUJD")),
            msg("u1#2", 1, "user", "", kind = "image", image = ImagePayload(mime = "image/jpeg", lazy = true)),
            msg("e1", 2, "assistant", err),
        )
        val lines = chatLines(items.map(::LineItem)).lines
        val tail = lines.last() as ChatLine.ApiError
        val candidate = failedTurnToResend(lines, items, tail.id)
        assertTrue(canResendFailedTurn(candidate))
        var fetches = 0
        val resolved = resolveFailedTurnPayload(
            candidate, key,
            fetchFullText = { _, _ -> "" },
            fetchImage = { _, _ -> fetches++; byteArrayOf(1, 2, 3) },
        ) as ResolvedPayload.Ready
        assertEquals(1, fetches)
        assertEquals(2, resolved.payload.images.size)
        assertEquals("QUJD", resolved.payload.images[0].data)
        assertEquals(Base64.getEncoder().encodeToString(byteArrayOf(1, 2, 3)), resolved.payload.images[1].data)
        assertTrue(resolved.payload.text.contains("kind=\"edit\""))
        assertTrue(resolved.payload.text.contains("<persona-file"))
        assertTrue(resolved.payload.text.contains("<attached_images>"))
        assertTrue(resolved.payload.text.contains("Check this diff"))
        assertFalse(resolved.payload.text.contains("realtime hub snapshot"))
        assertFalse(resolved.payload.text.contains("[Image #1]"))

        // Captured outgoing payload wins without refetching lazy images.
        val capturedItems = listOf(
            msg("u1#0", 1, "user", "Look here", clientMsgId = "cid-1"),
            msg("u1#1", 1, "user", "", kind = "image", clientMsgId = "cid-1", image = ImagePayload(mime = "image/png", lazy = true)),
            msg("e1", 2, "assistant", err),
        )
        val capturedLines = chatLines(capturedItems.map(::LineItem)).lines
        val capturedCand = failedTurnToResend(
            capturedLines, capturedItems, capturedLines.last().id,
            captured = mapOf("cid-1" to OutgoingPayload("<persona-file kind=\"video\" path=\"/tmp/a.mov\"/>Look here", listOf(ImagePayload("image/png", "U0hPVA==")))),
        )
        var capturedFetches = 0
        val capturedResolved = resolveFailedTurnPayload(
            capturedCand, key,
            fetchFullText = { _, _ -> "" },
            fetchImage = { _, _ -> capturedFetches++; null },
        ) as ResolvedPayload.Ready
        assertEquals(0, capturedFetches)
        assertEquals("U0hPVA==", capturedResolved.payload.images.single().data)

        // Statically unrecoverable image (neither inline nor lazy) is withheld.
        val brokenItems = listOf(
            msg("u1", 1, "user", "", kind = "image", image = ImagePayload(mime = "image/png", data = "", lazy = null)),
            msg("e1", 2, "assistant", err),
        )
        val brokenLines = chatLines(brokenItems.map(::LineItem)).lines
        val brokenCand = failedTurnToResend(brokenLines, brokenItems, brokenLines.last().id)
        assertFalse(canResendFailedTurn(brokenCand))
        assertEquals(
            ResolvedPayload.Failed(PayloadRecoveryFailure.ImagesUnavailable),
            resolveFailedTurnPayload(brokenCand, key, { _, _ -> "" }, { _, _ -> null }),
        )

        // Lazy image fetch returning null aborts cleanly instead of dropping the image.
        val lazyFailItems = listOf(
            msg("u2#0", 1, "user", "Explain this"),
            msg("u2#1", 1, "user", "", kind = "image", image = ImagePayload(mime = "image/png", lazy = true)),
            msg("e2", 2, "assistant", err),
        )
        val lazyFailLines = chatLines(lazyFailItems.map(::LineItem)).lines
        val lazyFailCand = failedTurnToResend(lazyFailLines, lazyFailItems, lazyFailLines.last().id)
        assertTrue(canResendFailedTurn(lazyFailCand))
        assertEquals(
            ResolvedPayload.Failed(PayloadRecoveryFailure.ImagesUnavailable),
            resolveFailedTurnPayload(lazyFailCand, key, { _, _ -> "" }, { _, _ -> null }),
        )

        // Truncated text fetches full text and aborts with TextUnavailable on failure.
        val truncItems = listOf(
            msg("u1", 1, "user", "preview...", fullSize = 40_000),
            msg("e1", 2, "assistant", err),
        )
        val truncLines = chatLines(truncItems.map(::LineItem)).lines
        val truncCand = failedTurnToResend(truncLines, truncItems, truncLines.last().id)
        assertTrue(canResendFailedTurn(truncCand))
        assertEquals(
            ResolvedPayload.Ready(OutgoingPayload("complete original prompt text")),
            resolveFailedTurnPayload(truncCand, key, { _, _ -> "complete original prompt text" }, { _, _ -> null }),
        )
        assertEquals(
            ResolvedPayload.Failed(PayloadRecoveryFailure.TextUnavailable),
            resolveFailedTurnPayload(truncCand, key, { _, _ -> error("offline") }, { _, _ -> null }),
        )
    }

    @Test fun waitForAssistantCompactionHandlesDoneFailedAndTimeout() = runTest {
        val prev = SessionCompaction(state = "done", startedAt = "2026-12-07T11:00:00Z", finishedAt = "2026-12-07T11:00:10Z")
        val flow = MutableStateFlow<Session?>(baseSession(assistant = true, compaction = prev))
        val deferred = async { waitForAssistantCompaction(flow, prev, timeoutMs = 5_000L) }
        runCurrent()
        flow.value = baseSession(assistant = true, compaction = SessionCompaction(state = "running", startedAt = "2026-12-07T12:00:00Z"))
        runCurrent()
        assertFalse(deferred.isCompleted)
        flow.value = baseSession(assistant = true, compaction = SessionCompaction(state = "done", startedAt = "2026-12-07T12:00:00Z", finishedAt = "2026-12-07T12:00:08Z"))
        assertEquals(CompactionOutcome.Done, deferred.await().outcome)

        val failFlow = MutableStateFlow<Session?>(baseSession(assistant = true))
        val failDef = async { waitForAssistantCompaction(failFlow, null, timeoutMs = 5_000L) }
        runCurrent()
        failFlow.value = baseSession(assistant = true, compaction = SessionCompaction(state = "running", startedAt = "2026-12-07T12:00:00Z"))
        runCurrent()
        failFlow.value = baseSession(assistant = true, compaction = SessionCompaction(state = "failed", startedAt = "2026-12-07T12:00:00Z", error = "too short"))
        val failRes = failDef.await()
        assertEquals(CompactionOutcome.Failed, failRes.outcome)
        assertEquals("too short", failRes.error)

        val timeoutFlow = MutableStateFlow<Session?>(baseSession(assistant = true))
        val timeoutDef = async { waitForAssistantCompaction(timeoutFlow, null, timeoutMs = 500L) }
        advanceTimeBy(600L)
        assertEquals(CompactionOutcome.TimedOut, timeoutDef.await().outcome)
    }

    @Test fun terminalCompactionWatcherEnforcesWorkingBoundaryAndErrorRules() = runTest {
        val initial = listOf(msg("e1", 10, "assistant", "Request too large (max 32MB)."))
        val sessionFlow = MutableStateFlow<Session?>(baseSession(status = "idle"))
        val itemsFlow = MutableStateFlow(initial)
        val snapshot = snapshotTerminalCompaction(initial, "cmd-1")

        // Antigravity system notice anchoring: pre-command checkpoint does NOT satisfy, post-command DOES.
        val agySnap = snapshotTerminalCompaction(initial, "agy-cmd-1")
        val preCmd = initial + listOf(
            msg("11#0", 11, "system", "上下文已压缩", kind = "notice", compact = CompactBoundary(preTokens = 18000)),
            msg("12#0", 12, "system", "压缩上下文", kind = "notice", clientMsgId = "agy-cmd-1"),
        )
        assertFalse(hasPostCommandBoundary(preCmd, agySnap))
        val postCmd = preCmd + msg("13#0", 13, "system", "上下文已压缩", kind = "notice", compact = CompactBoundary(preTokens = 12000))
        assertTrue(hasPostCommandBoundary(postCmd, agySnap))

        // Happy path: working arrives even before markDelivered -> boundary -> idle -> Done.
        val watcher = TerminalCompactionWatcher(this, snapshot, sessionFlow, itemsFlow, timeoutMs = 5_000L, settleMs = 50L)
        sessionFlow.value = baseSession(status = "working")
        runCurrent()
        watcher.markDelivered()
        itemsFlow.value = initial + msg("c1", 11, "assistant", "上下文已压缩", kind = "notice", compact = CompactBoundary(trigger = "manual"))
        sessionFlow.value = baseSession(status = "idle")
        assertEquals(CompactionOutcome.Done, watcher.await())

        // Post-command error fails unconditionally even when a boundary also appeared.
        val errSession = MutableStateFlow<Session?>(baseSession(status = "working"))
        val errItems = MutableStateFlow(initial)
        val errWatcher = TerminalCompactionWatcher(this, snapshot, errSession, errItems, timeoutMs = 5_000L, settleMs = 50L)
        errWatcher.markDelivered()
        errItems.value = initial + listOf(
            msg("c1", 11, "assistant", "上下文已压缩", kind = "notice", compact = CompactBoundary(trigger = "manual")),
            msg("e2", 12, "assistant", "API Error: 500 internal error"),
        )
        assertEquals(CompactionOutcome.Failed, errWatcher.await())

        // Returning idle after working without a boundary settles to Failed.
        val noBoundSession = MutableStateFlow<Session?>(baseSession(status = "working"))
        val noBoundItems = MutableStateFlow(initial)
        val noBoundWatcher = TerminalCompactionWatcher(this, snapshot, noBoundSession, noBoundItems, timeoutMs = 5_000L, settleMs = 50L)
        noBoundWatcher.markDelivered()
        noBoundSession.value = baseSession(status = "idle")
        advanceTimeBy(100L)
        assertEquals(CompactionOutcome.Failed, noBoundWatcher.await())
    }

    @Test fun controllerResendsAfterAssistantAndTerminalCompactionAndAbortsOnFailure() = runTest {
        val resources = RuntimeEnvironment.getApplication().resources
        val sent = mutableListOf<Triple<String, String, List<ImagePayload>>>()
        val notices = mutableListOf<String>()
        var compactCalls = 0
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) {
                sent += Triple(clientMessageId, text, emptyList())
            }
            override suspend fun send(
                session: SessionKey, text: String, clientMessageId: String, clearDraft: String?,
                launcher: String?, model: String?, via: String?, images: List<ImagePayload>,
            ) {
                sent += Triple(clientMessageId, text, images)
            }
        }
        val repo = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(loading = false))
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
            override suspend fun loadImage(session: SessionKey, itemId: String) = byteArrayOf(7, 8, 9)
        }
        val api = object : AssistantManagement {
            override suspend fun warm() = Unit
            override suspend fun endConversation(session: SessionKey) = Unit
            override suspend fun compactConversation(session: SessionKey) { compactCalls++ }
            override suspend fun tasks() = emptyList<ScheduledTask>()
            override suspend fun saveTask(task: ScheduledTask) = task
            override suspend fun deleteTask(id: String) = Unit
            override suspend fun runTask(id: String) = key
            override suspend fun freshTask(id: String) = ScheduledTask(id)
            override suspend fun runs() = emptyList<Run>()
            override suspend fun notes() = AssistantNotes()
            override suspend fun setNotes(text: String) = Unit
            override suspend fun memory() = emptyList<MemoryFile>()
            override suspend fun saveMemory(name: String, content: String) = Unit
            override suspend fun deleteMemory(name: String) = Unit
        }

        // 1. Assistant mode: compacts and resends original message with lazy image bytes.
        val items = listOf(
            msg("u1#0", 1, "user", "Summarize this chart"),
            msg("u1#1", 1, "user", "", kind = "image", image = ImagePayload(mime = "image/png", lazy = true)),
            msg("e1", 2, "assistant", "API Error: 400 prompt length 1202961 exceeds max length 1040384"),
        )
        val lines = chatLines(items.map(::LineItem)).lines
        val tail = lines.last() as ChatLine.ApiError
        val sessionFlow = MutableStateFlow<Session?>(baseSession(assistant = true, turnErrorCode = CONTEXT_TOO_LONG_CODE))
        val itemsFlow = MutableStateFlow(items)
        val controller = CompactResendController(
            key = key, scope = this, resources = resources, repository = repo, sender = sender,
            sessionFlow = sessionFlow, itemsFlow = itemsFlow, assistantManagement = { api },
            refreshSessions = {}, followEnd = {}, onNotice = notices::add,
            uuid = { "resend-1" }, timeoutMs = 5_000L, settleMs = 50L,
        )
        assertTrue(controller.trigger(tail.id, CompactResendMode.Assistant, lines, items))
        // Double-click ignored while in progress.
        assertFalse(controller.trigger(tail.id, CompactResendMode.Assistant, lines, items))
        runCurrent()
        assertEquals(CompactResendPhase.Compacting, controller.uiState.value.phase)
        assertEquals(1, compactCalls)
        sessionFlow.value = baseSession(assistant = true, compaction = SessionCompaction(state = "running", startedAt = "2026-12-07T12:01:00Z"))
        runCurrent()
        sessionFlow.value = baseSession(assistant = true, compaction = SessionCompaction(state = "done", startedAt = "2026-12-07T12:01:00Z", finishedAt = "2026-12-07T12:01:05Z"))
        advanceUntilIdle()
        assertEquals(1, sent.size)
        assertEquals("Summarize this chart", sent[0].second)
        assertEquals(Base64.getEncoder().encodeToString(byteArrayOf(7, 8, 9)), sent[0].third.single().data)
        assertEquals(CompactResendPhase.Idle, controller.uiState.value.phase)

        // 2. Assistant compaction refusal: stops without resending and surfaces error.
        sent.clear()
        val refusingApi = object : AssistantManagement by api {
            override suspend fun compactConversation(session: SessionKey) {
                throw AssistantRefused("busy", "Already busy")
            }
        }
        val failingController = CompactResendController(
            key = key, scope = this, resources = resources, repository = repo, sender = sender,
            sessionFlow = sessionFlow, itemsFlow = itemsFlow, assistantManagement = { refusingApi },
            refreshSessions = {}, followEnd = {}, onNotice = notices::add,
            uuid = { "resend-2" }, timeoutMs = 5_000L, settleMs = 50L,
        )
        assertTrue(failingController.trigger(tail.id, CompactResendMode.Assistant, lines, items))
        advanceUntilIdle()
        assertTrue(sent.isEmpty())
        assertEquals(CompactResendPhase.Idle, failingController.uiState.value.phase)
        assertNotNull(failingController.uiState.value.errorMessage)

        // 3. Terminal mode: sends internal /compact, waits for working -> boundary -> idle, then resends.
        sent.clear()
        val termItems = listOf(
            msg("u1", 1, "user", "Fix the build"),
            msg("e1", 2, "assistant", "Request too large (max 32MB)."),
        )
        val termLines = chatLines(termItems.map(::LineItem)).lines
        val termTail = termLines.last() as ChatLine.ApiError
        val termSessionFlow = MutableStateFlow<Session?>(baseSession(status = "idle", agent = "claude", turnErrorCode = IMAGE_LIMIT_CODE))
        val termItemsFlow = MutableStateFlow(termItems)
        var nextId = 0
        val ids = listOf("internal-compact-id", "resend-payload-id")
        val termController = CompactResendController(
            key = key, scope = this, resources = resources, repository = repo, sender = sender,
            sessionFlow = termSessionFlow, itemsFlow = termItemsFlow, assistantManagement = { null },
            refreshSessions = {}, followEnd = {}, onNotice = notices::add,
            uuid = { ids[nextId++] }, timeoutMs = 5_000L, settleMs = 50L,
        )
        assertTrue(termController.trigger(termTail.id, CompactResendMode.ClaudeTerminal, termLines, termItems))
        runCurrent()
        assertEquals(1, sent.size)
        assertEquals("/compact", sent[0].second)
        assertEquals("internal-compact-id", sent[0].first)
        termSessionFlow.value = baseSession(status = "working", agent = "claude")
        runCurrent()
        termItemsFlow.value = termItems + msg("c1", 3, "assistant", "上下文已压缩", kind = "notice", compact = CompactBoundary(trigger = "manual"))
        termSessionFlow.value = baseSession(status = "idle", agent = "claude")
        advanceUntilIdle()
        assertEquals(2, sent.size)
        assertEquals("Fix the build", sent[1].second)
        assertEquals("resend-payload-id", sent[1].first)
        assertEquals(CompactResendPhase.Idle, termController.uiState.value.phase)
    }
}
