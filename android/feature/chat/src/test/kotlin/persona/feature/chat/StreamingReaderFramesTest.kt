package persona.feature.chat

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.isDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestCoroutineScheduler
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlin.math.abs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.chatlist.ChatListState
import persona.core.chatlist.rememberChatListState
import persona.core.chatlist.scrollToRecord
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.StatusLineState
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.PlacedMessages

/** Advances one Compose frame at a time through the real transcript, including the commit and parse boundaries. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
class StreamingReaderFramesTest {
    @get:Rule val rule = createComposeRule()

    @Test fun crossingTheVirtualizationThresholdKeepsTheVisibleReplyThroughPublicationAndCompletion() {
        val initial = replyText(21)
        val longReply = "$initial\n\n${replyText(17, finalTail, firstParagraph = 21)}"
        assertTrue(initial.length < VIRTUAL_REPLY_CHARS)
        assertTrue(longReply.length >= VIRTUAL_REPLY_CHARS)
        Reader(initial).use { reader ->
            reader.mount()
            reader.followingFrames("initial reply", initialTail)
            reader.updateText(longReply)
            reader.followingFrames("live delta with a busy parser", initialTail, finalTail)
            reader.commit(initial, fullSize = longReply.length)
            reader.followingFrames("long structural snapshot, parse pending", initialTail, finalTail)
            reader.followingFrames("long reply tile publication", initialTail, finalTail, parse = true)
            reader.assertTail(finalTail)
            reader.finish(longReply)
            reader.followingFrames("long reply completion, parse pending", finalTail)
            reader.followingFrames("long reply final Markdown", finalTail, parse = true)
            reader.assertCompleted()
            assertTrue("the long reply eventually publishes Markdown tiles", reader.visibleKeys().any {
                transcriptLineKey(it) == reader.replyKey && it != reader.replyKey
            })
        }
    }

    @Test fun shortReplyFollowsThroughStatusRemovalWorkCollapseAndFooterMount() = completionKeepsFollowing(0)

    @Test fun multiScreenReplyFollowsThroughStatusRemovalWorkCollapseAndFooterMount() = completionKeepsFollowing(21)

    private fun completionKeepsFollowing(paragraphs: Int) {
        val initial = replyText(paragraphs)
        val completed = "$initial\n\n$finalTail"
        Reader(initial).use { reader ->
            reader.mount()
            assertEquals(STATUS_ROW, reader.visibleKeys().first())
            rule.onNodeWithTag(footerTag).assertDoesNotExist()
            reader.followingFrames("streaming", initialTail)
            reader.updateText(completed)
            reader.followingFrames("final live delta", initialTail, finalTail, parse = true)
            reader.assertTail(finalTail)
            reader.commit(completed)
            reader.followingFrames("structural commit", finalTail)
            reader.finish(completed)
            reader.followingFrames("status removal and work collapse", finalTail)
            reader.followingFrames("settled Markdown and actions", finalTail, parse = true)
            reader.assertCompleted()
        }
    }

    @Test fun aCanonicalCommitKeepsTheSameVisibleReplyAfterTheLiveHolderClears() {
        val initial = replyText(21)
        val completed = "$initial\n\n$finalTail"
        Reader(initial).use { reader ->
            reader.mount()
            reader.updateText(completed)
            reader.followingFrames("last synthetic text", initialTail, finalTail, parse = true)
            reader.assertTail(finalTail)
            // Clear publishes the retained draft while the projection still has the previous structural row.
            reader.clearLiveTextBeforeProjection(completed)
            reader.followingFrames("cleared holder with stale projected items", finalTail, parse = true)
            reader.applyProjection()
            reader.followingFrames("retained draft with the same display ID", finalTail, parse = true)
            reader.finish(completed, canonical = true)
            reader.followingFrames("canonical item with the same display ID", finalTail, parse = true)
            reader.assertCompleted()
        }
    }

    @Test fun aReaderHalfwayThroughTheReplyKeepsTheSameTextAtTheSamePixel() {
        val initial = replyText(21)
        val completed = "$initial\n\n${replyText(17, finalTail, firstParagraph = 21)}"
        Reader(initial).use { reader ->
            reader.mount()
            reader.followingFrames("before scrolling", initialTail)
            val (words, anchor) = reader.scrollIntoReply(parse = true)

            reader.updateText(completed)
            reader.readingFrames("delta crossing the threshold", words, anchor, count = 10, parse = true)
            reader.commit(completed)
            reader.readingFrames("structural commit", words, anchor, count = 6, parse = false)
            reader.finish(completed)
            reader.readingFrames("work collapse and final Markdown", words, anchor, count = 24, parse = true)
            assertTrue("the live work collapsed while reading", reader.list.expanded.isEmpty())
        }
    }

    @Test fun completingAColdReplyKeepsTheRawTextAnchorUntilTheReaderFollowsAgain() {
        val initial = replyText(21)
        val completed = "$initial\n\n$finalTail"
        Reader(initial).use { reader ->
            reader.mount(parse = false)
            val (words, anchor) = reader.scrollIntoReply(parse = false)
            assertFalse("the slow parser has not published paragraph rows", reader.visibleKeys().any {
                transcriptLineKey(it) == reader.replyKey && it != reader.replyKey
            })
            reader.updateText(completed)
            reader.finish(completed)
            reader.readingFrames("cold reading through completion and Markdown readiness", words, anchor, count = 24, parse = true)
            reader.followCompletedReply()
        }
    }

    @Test
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    fun completingOneTallParagraphKeepsTheGlyphAtTheSamePixelWithMotionEnabled() {
        val markers = (1..24).map { "Observation number $it." }
        val words = " The notes record what happened and include enough context to review each conclusion."
        val initial = markers.joinToString(" ", postfix = " $initialTail") { it + words.repeat(3) }
        val completed = "$initial${words.repeat(8)} $finalTail"
        assertTrue(initial.length >= VIRTUAL_REPLY_CHARS)
        Reader(initial, reduceMotion = false).use { reader ->
            reader.mount()
            val (marker, anchor) = reader.scrollIntoReply(parse = true, markers = markers)
            reader.assertTallWordTile()
            reader.updateText(completed)
            reader.readingFrames("the final delta grows the same paragraph", marker, anchor, count = 12, parse = true)
            reader.commit(completed)
            reader.finish(completed)
            reader.readingFrames("the paragraph finalizes and work collapses", marker, anchor, count = 24, parse = true)
            assertTrue("the live work collapsed while reading", reader.list.expanded.isEmpty())
            reader.followCompletedReply()
        }
    }

    @Test fun aReaderInHistoryKeepsTheSameTextAtTheSamePixel() {
        val initial = replyText(21)
        val completed = "$initial\n\n${replyText(17, finalTail, firstParagraph = 21)}"
        Reader(initial).use { reader ->
            reader.mount()
            reader.goToHistory()
            val anchor = checkNotNull(reader.wordBounds(historyMarker)) { "The navigation exposes a history text row" }
            reader.updateText(completed)
            reader.readingFrames("the reply grows below history", historyMarker, anchor, count = 10, parse = true)
            reader.commit(completed)
            reader.finish(completed)
            reader.readingFrames("history during work collapse and final Markdown", historyMarker, anchor, count = 24, parse = true)
            assertTrue("the live work collapsed while reading history", reader.list.expanded.isEmpty())
        }
    }

    private inner class Reader(initial: String, private val reduceMotion: Boolean = true) : AutoCloseable {
        private val session = SessionKey("computer", "conversation")
        private val tool = Item("check", 22, role = "assistant", kind = "tool_use", toolUseId = "check",
            toolName = "Bash", toolInput = buildJsonObject { put("command", "check notes") })
        private val earlier = (1..8).flatMap { n ->
            listOf(
                Item("history-$n", n * 2 - 1, role = "user", kind = "text", text = "Earlier question number $n."),
                Item("history-reply-$n", n * 2, role = "assistant", kind = "text", text = "Earlier answer number $n."),
            )
        } + Item("question", 21, role = "user", kind = "text", text = "Please summarize the notes.") + tool
        private val draft = Item(displayId, 23, role = "assistant", kind = "text", text = initial)
        private val holder = MutableStateFlow(initial)
        private var snapshot by mutableStateOf(ChatSnapshot(loading = false, items = earlier + draft,
            streamingItemIds = setOf(displayId), liveText = mapOf(displayId to holder)))
        // Match the page's structural equality. A final snapshot may have a distinct, equal list.
        private var projectedFrom by mutableStateOf(snapshot.items)
        private var working by mutableStateOf(true)
        private val scheduler = TestCoroutineScheduler()
        private val parser = CoroutineScope(SupervisorJob() + StandardTestDispatcher(scheduler))
        private val cache = ChatMarkdownCache(scope = parser)
        private val timeline = ChatTimeline()
        private val repository = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(snapshot)
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        private val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        private lateinit var transcriptScope: CoroutineScope
        private var observeDraws = false
        private val drawnPositions = mutableListOf<Pair<Int, Int>>()
        lateinit var list: ChatListState
            private set
        lateinit var replyKey: String
            private set

        fun mount(parse: Boolean = true) {
            rule.mainClock.autoAdvance = false
            rule.setContent {
                PersonaTheme(style = AppStyle.Glass, reduceMotion = reduceMotion) {
                    Box(Modifier.width(400.dp).height(480.dp).drawWithContent {
                        drawContent()
                        if (observeDraws) {
                            drawnPositions.add(list.list.firstVisibleItemIndex to list.list.firstVisibleItemScrollOffset)
                        }
                    }) { Transcript() }
                }
            }
            advanceFrames(count = 16, parse = parse) {}
            assertTrue("the reader starts at the latest end", list.restored && list.followsEnd)
            assertTail(initialTail)
            rule.runOnIdle {
                val projection = timeline.lines(projectedFrom, true, emptySet())
                replyKey = projection.lines.single { it.replyItem()?.id == displayId }.contentKey
                list.setExpanded(liveWorkIds(projection.lines).also { assertEquals("one live work group", 1, it.size) })
            }
            advanceFrames(count = 6, parse = parse) {}
            val expanded = timeline.lines(projectedFrom, true, list.expanded)
            assertTrue("expanded work contributes transcript steps", expanded.lines.any { it is ChatLine.Step })
        }

        @Composable
        private fun Transcript() {
            val context = LocalContext.current
            val loader = remember { ImageLoader.Builder(context).build() }
            DisposableEffect(loader) { onDispose { loader.shutdown() } }
            val chatList = rememberChatListState()
            list = chatList
            val scope = rememberCoroutineScope()
            transcriptScope = scope
            val search = remember { ChatSearchState() }
            val menu = remember { MessageMenuState() }
            val actions = remember {
                ChatRowActions(session, fullText = { it.text.orEmpty() }, openPath = null, photos = null,
                    pictures = { emptyList() }, openImages = { _, _ -> }, menu = menu, retryLineId = null, onRetry = {})
            }
            val liveItems = remember { ChatLiveItems() }
            val layout = remember { VirtualChatReplies() }
            val current = snapshot
            val projected = projectedFrom
            val openWork = chatList.expanded
            val live = working
            val projection = remember(projected, live, openWork) { timeline.lines(projected, live, openWork) }
            val lines = remember(projection) { projection.lines.asReversed() }
            val baseline = remember(lines, live) { listOfNotNull(STATUS_ROW.takeIf { live }) + lines.map(ChatLine::contentKey) }
            val keys = layout.expandKeys(baseline, lines, selection = null, picking = false)
            ChatPageContentEffects(
                chatList, openWork, liveWorkIds(lines), remember { mutableStateOf(emptySet()) },
                emptySet(), projection, emptySet(), {}, menuWrites = false, menu, {}, { _, _ -> },
                childSessionId = null, remember { SubagentFolds() }, liveItems, remember { MarkdownPrewarm() }, cache,
                markdownPaths = null, remember { mutableStateOf(null) },
            )
            ChatPageListEffects(
                session, repository, chatList, search, lines, keys, ready = true, entry = null, hasOlder = false,
                loadingOlder = false, loading = false, onFreeze = {}, onFollow = {}, feedback = null,
                notice = remember { mutableStateOf(null) }, res = LocalResources.current, foldErrors = emptySet(),
                decisionSource = null, offline = false, jumpItem = remember { mutableStateOf(null) },
                headerFold = remember(scope) { ChatHeaderFold(scope) }, foldsHeader = false, reduceMotion = reduceMotion,
                headerBusy = false, list = chatList.list, seenBlocked = true,
                currentLinesByKey = rememberUpdatedState(lines.associateBy(ChatLine::contentKey)),
                reportedSeen = remember { mutableStateOf(null) }, canonicalItemIds = current.canonicalItemIds,
            )
            CompositionLocalProvider(LocalChatMarkdownCache provides cache, LocalChatRowActions provides actions,
                LocalCanonicalItemIds provides current.canonicalItemIds, LocalLiveAnswerId provides displayId.takeIf { live }) {
                ChatPageReaderContent(
                    pagePaddingValues = PaddingValues(0.dp), closeoutShown = null, closeoutWork = null,
                    key = session, chatList = chatList, search = search, lines = lines, list = chatList.list,
                    listKeys = baseline, virtualReplies = layout, foldsHeader = false,
                    headerScroll = remember { object : NestedScrollConnection {} }, contentPlans = emptyMap(),
                    renderStyle = ChatRenderStyle.Assistant, planSheet = remember { mutableStateOf(false) },
                    sheetPlan = remember { mutableStateOf(null) }, glass = true, agentChat = false, scope = scope,
                    timeline = timeline, timelineVersion = remember { mutableStateOf(0) }, onFreeze = {},
                    newestVisibleItem = remember { mutableStateOf(null) }, readThrough = null, snapshot = current,
                    deferCount = true, placed = PlacedMessages(emptyMap(), emptyList()), pendingDay = null,
                    heldRows = emptyList(), heldActions = null, undeliveredRows = emptyList(), undeliveredBusy = emptySet(),
                    onUndeliveredAction = null, composerDeliveries = emptyMap(),
                    deliveryActions = remember { ChatDeliveryActions(sender) }, readOnly = false, onDeliveryAction = null,
                    sendReceipts = emptyList(), canSend = true, onStatusDetails = {}, terminal = null, composerService = null,
                    composer = remember { ChatComposerState() }, repository = repository, feedback = null, onNotice = {},
                    errorLine = null, readyLine = null, assistantStatus = StatusLineState(processing = true).takeIf { live },
                    projectedFrom = projected, messages = emptyList(), textUpdates = emptyMap(),
                    contentUserImages = emptyMap(), contentHiddenImages = emptySet(),
                    contentWorkGroups = lines.filterIsInstance<ChatLine.Work>().associateBy { it.id },
                    contentLastSteps = emptyMap(), contentSourceLabels = emptySet(), waitingOnYou = false,
                    foldsBackground = false, onTerminal = null, lastUserId = null, turnFix = null, fixModel = null,
                    turnModelActions = null, openRecap = null, taskHost = null, folding = emptySet(), foldErrors = emptyMap(),
                    onToggle = {}, onExpand = {}, onFullText = {}, loader = loader, session = null, machineName = null,
                    subagentCards = false, messageMenu = menu, turnLauncher = null, earlierEngines = null,
                    onReadEarlierText = { _, _ -> },
                )
            }
        }

        fun updateText(text: String) = rule.runOnIdle { holder.value = text }
        fun commit(text: String, fullSize: Int? = null) = rule.runOnIdle {
            snapshot = snapshot.copy(items = earlier + draft.copy(text = text, fullSize = fullSize))
            projectedFrom = snapshot.items
        }

        fun clearLiveTextBeforeProjection(text: String) = rule.runOnIdle {
            snapshot = snapshot.copy(items = earlier + draft.copy(text = text), liveText = emptyMap(), streamingItemIds = emptySet())
        }

        fun applyProjection() = rule.runOnIdle { projectedFrom = snapshot.items }

        fun finish(text: String, canonical: Boolean = false) = rule.runOnIdle {
            snapshot = snapshot.copy(items = earlier + draft.copy(text = text), liveText = emptyMap(),
                streamingItemIds = emptySet(), canonicalItemIds = if (canonical) mapOf(displayId to "segment:reply#0") else emptyMap())
            projectedFrom = snapshot.items
            working = false
        }

        fun goToHistory() {
            rule.runOnIdle {
                val historyKey = timeline.lines(projectedFrom, working, list.expanded).lines
                    .single { it.replyItem()?.id == "history-reply-4" }.contentKey
                transcriptScope.launch { assertTrue(list.scrollToRecord(historyKey)) }
            }
            advanceFrames(count = 8, parse = true) {}
        }

        fun advanceFrames(count: Int, parse: Boolean, sample: (Int) -> Unit) {
            repeat(count) { frame ->
                if (parse) scheduler.runCurrent()
                rule.mainClock.advanceTimeByFrame()
                rule.waitForIdle()
                sample(frame + 1)
            }
        }

        fun scrollIntoReply(parse: Boolean, markers: List<String> = (0 until 21).map(::paragraphMarker)): Pair<String, Rect> {
            rule.onNodeWithTag(listTag).performTouchInput {
                swipeDown(startY = top + 32, endY = bottom - 32, durationMillis = 600)
            }
            settleGesture(parse)
            assertFalse("the drag enters reading mode", list.followsEnd)
            val viewport = viewport()
            val witness = markers.mapNotNull { marker ->
                wordBounds(marker)?.let { marker to it }
            }.minByOrNull { (_, bounds) -> abs(bounds.center.y - viewport.center.y) }
            return checkNotNull(witness) { "The drag exposes a reply paragraph" }.also { (_, anchor) ->
                assertTrue("the witness is in the middle of the viewport", anchor.top > viewport.top && anchor.bottom < viewport.bottom)
            }
        }

        private fun settleGesture(parse: Boolean) {
            repeat(90) {
                advanceFrames(count = 1, parse = parse) {}
                if (rule.runOnIdle { !list.list.isScrollInProgress }) return
            }
            error("The test gesture did not finish scrolling")
        }

        fun followingFrames(stage: String, vararg tails: String, parse: Boolean = false) {
            rule.runOnIdle { observeDraws = true }
            try {
                advanceFrames(count = if (parse) 16 else 6, parse = parse) { frame ->
                    val label = "$stage, frame $frame"
                    rule.runOnIdle {
                        assertTrue("$label lost followsEnd", list.followsEnd)
                        assertEquals("$label moved off index zero", 0, list.list.firstVisibleItemIndex)
                        assertEquals("$label moved off offset zero", 0, list.list.firstVisibleItemScrollOffset)
                        drawnPositions.forEach { assertEquals("$label drew an off-end viewport", 0 to 0, it) }
                        drawnPositions.clear()
                    }
                    assertTrue("$label lost the reply's stable list key", visibleKeys().contains(replyKey))
                    assertTail(*tails, label = label)
                }
            } finally {
                rule.runOnIdle { observeDraws = false }
            }
        }

        fun readingFrames(stage: String, words: String, anchor: Rect, count: Int, parse: Boolean) {
            advanceFrames(count, parse) { frame ->
                val label = "$stage, frame $frame"
                assertFalse("$label returned to following", list.followsEnd)
                val actual = wordBounds(words)
                assertNotNull("$label lost the reading text", actual)
                assertEquals("$label shifted the reading text", anchor.top, actual!!.top, 1f)
            }
        }

        fun followCompletedReply() {
            rule.runOnIdle { list.returnToLatest() }
            advanceFrames(count = 16, parse = true) {}
            followingFrames("back to the finalized reply", finalTail, parse = true)
            assertCompleted()
        }

        fun assertCompleted() {
            assertEquals("the status row was removed and the reply is newest", replyKey, visibleKeys().first())
            assertTrue("the previously expanded work collapsed", list.expanded.isEmpty())
            val footer = rule.onNodeWithTag(footerTag, useUnmergedTree = true)
            val node = footer.fetchSemanticsNode()
            assertTrue("the reply actions are outside the viewport: ${footer.getUnclippedBoundsInRoot()}, " +
                "clipped ${node.boundsInRoot}, viewport ${viewport()}, rows ${describeRows()}", footer.isDisplayed())
        }

        fun visibleKeys(): List<Any> = rule.runOnIdle { list.list.layoutInfo.visibleItemsInfo.map { it.key } }
        fun viewport(): Rect = rule.onNodeWithTag(listTag).fetchSemanticsNode().boundsInRoot

        fun assertTallWordTile() {
            val blocks = rule.runOnIdle {
                list.list.layoutInfo.visibleItemsInfo.filter { transcriptLineKey(it.key) == replyKey && it.key != replyKey }
            }
            assertEquals("the visible reply has one Markdown tile", 1, blocks.size)
            assertTrue("the tile itself is taller than the viewport", blocks.single().size > viewport().height)
        }

        fun assertTail(vararg tails: String, label: String = "reply") {
            val viewport = viewport()
            val tail = tails.mapNotNull { wordBounds(it) }.maxByOrNull(Rect::bottom)
            val placement = if (tail == null) {
                val unclipped = tails.map { wordBounds(it, requireVisible = false) }
                ", glyph positions $unclipped, viewport $viewport, rows ${describeRows()}"
            } else ""
            assertNotNull("$label lost the rendered tail (${tails.joinToString()})$placement", tail)
            assertTrue("$label drew reply text away from the bottom edge ($tail in $viewport)",
                tail!!.bottom >= viewport.bottom - viewport.height * 0.28f && tail.bottom <= viewport.bottom)
        }

        private fun describeRows(): String = rule.runOnIdle {
            val layout = list.list.layoutInfo
            "${layout.viewportStartOffset}..${layout.viewportEndOffset}: " + layout.visibleItemsInfo.take(6)
                .joinToString { "${it.key}[${it.index}] at ${it.offset}, height ${it.size}" }
        }

        /** Use glyph coordinates because a composed or even partially clipped Text node can hide the sought words. */
        fun wordBounds(words: String, requireVisible: Boolean = true): Rect? {
            val nodes = rule.onAllNodesWithText(words, substring = true, useUnmergedTree = true).fetchSemanticsNodes()
            return rule.runOnIdle {
                nodes.firstNotNullOfOrNull { node ->
                    val results = mutableListOf<TextLayoutResult>()
                    if (node.config.getOrNull(SemanticsActions.GetTextLayoutResult)?.action?.invoke(results) != true) {
                        return@firstNotNullOfOrNull null
                    }
                    results.firstNotNullOfOrNull { layout ->
                        val start = layout.layoutInput.text.indexOf(words)
                        if (start < 0) null else layout.getBoundingBox(start).translate(node.positionInRoot)
                            .takeIf { !requireVisible || it.overlaps(node.boundsInRoot) }
                    }
                }
            }
        }

        override fun close() { parser.cancel() }
    }

    private companion object {
        const val listTag = "chat-message-list"
        const val displayId = "realtime-delta:reply#0"
        const val footerTag = "reply-action-bar-$displayId"
        const val initialTail = "Current conclusion."
        const val finalTail = "Final conclusion."
        const val historyMarker = "Earlier answer number 4."

        fun paragraphMarker(index: Int) = "Finding $index."

        fun replyText(paragraphs: Int, tail: String = initialTail, firstParagraph: Int = 0) = buildString {
            for (index in firstParagraph until firstParagraph + paragraphs) {
                append(paragraphMarker(index))
                append(" The notes put the observations in order so the reader can see what happened and see the details in context.\n\n")
            }
            append(tail)
        }
    }
}
