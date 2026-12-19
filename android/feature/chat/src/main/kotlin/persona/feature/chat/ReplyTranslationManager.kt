package persona.feature.chat

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import persona.core.contracts.Item
import persona.core.contracts.api.ReplyTranslationAnswer
import persona.core.contracts.api.ReplyTranslationBlock
import persona.core.contracts.api.ReplyTranslationEvent
import persona.core.contracts.api.ReplyTranslationMode
import persona.core.contracts.api.TranslationTransport
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.currentLocale
import persona.core.domain.lines.chatUsage
import persona.core.domain.translate.ReplyLanguage
import persona.core.domain.translate.ReplyTranslationAssembler
import persona.core.domain.translate.ReplyTranslationBlockState

/** Lifecycle phase of one reply's translation. */
internal enum class ReplyTranslationPhase {
    Idle,
    Starting,
    Streaming,
    Done,
    Failed,
    Stopped,
}

/** Per-message reply translation state observed by the reply body, status line, and footer button. */
@Immutable
internal data class ReplyTranslationUiState(
    val phase: ReplyTranslationPhase = ReplyTranslationPhase.Idle,
    val blocks: List<ReplyTranslationBlock>? = null,
    val suffix: String = "",
    val whole: String? = null,
    val blockStates: Map<String, ReplyTranslationBlockState> = emptyMap(),
    val error: String? = null,
    val notice: String? = null,
    val shown: Boolean = false,
    val mode: ReplyTranslationMode = ReplyTranslationMode.Bilingual,
    val target: String = "",
    val sourceText: String = "",
    val everShown: Boolean = false,
) {
    /** Running on the hub, or loading/starting the stream. */
    val running: Boolean get() = phase == ReplyTranslationPhase.Starting || phase == ReplyTranslationPhase.Streaming

    /** Something of the translation is ready to display on screen. */
    val hasText: Boolean
        get() = whole != null ||
            blockStates.values.any { it.text.isNotEmpty() } ||
            (blocks != null && phase == ReplyTranslationPhase.Done)

    /** Currently rendered on screen in place of or under the reply's words. */
    val visible: Boolean
        get() = shown && (blocks != null || whole != null) && !(phase == ReplyTranslationPhase.Failed && !hasText)

    /** Blocks reconstruct the exact original reply text. */
    val layoutMatches: Boolean
        get() = ReplyTranslationAssembler.layoutMatches(sourceText, blocks, suffix)

    /** Shown in place of the reply (Translation only, legacy whole-reply response, or mismatched layout). */
    val inPlace: Boolean
        get() = (blocks != null || whole != null) &&
            (whole != null || mode == ReplyTranslationMode.Translation || !layoutMatches)

    /** Hub found zero translatable blocks (reply is already in the target language). */
    val nothingToTranslate: Boolean
        get() = blocks != null && blocks.isEmpty() && phase == ReplyTranslationPhase.Done

    /** Display-mode toggle (Bilingual vs Translation only) is meaningful for this reply. */
    val switchable: Boolean
        get() = whole == null && !blocks.isNullOrEmpty() && layoutMatches

    /** Keeps the inline footer button visible even when `text_lang` matches the interface language (#21713). */
    val activeForFooter: Boolean
        get() = shown && (running || visible || phase == ReplyTranslationPhase.Failed || nothingToTranslate)

    fun translatedMarkdown(): String =
        ReplyTranslationAssembler.translatedMarkdown(blocks, suffix, blockStates, running, whole)

    fun copiedText(): String = when {
        whole != null -> whole
        blocks == null -> sourceText
        inPlace -> translatedMarkdown()
        else -> ReplyTranslationAssembler.copiedBilingual(blocks, suffix, blockStates, sourceText)
    }
}

/**
 * Manages per-message streaming reply translations (`POST /api/v1/translate/message`) within one conversation.
 * Handles start / poll / cancel, legacy non-streaming whole-reply fallback, `translation_gone` restarts,
 * `model_busy` Retry-After waiting, transient poll retries, display mode switching, and coroutine cleanup.
 */
@Stable
internal class ReplyTranslationManager(
    private val transport: TranslationTransport,
    private val scope: CoroutineScope,
    private val defaultErrorText: String,
    private val defaultMode: () -> ReplyTranslationMode = { ReplyTranslationMode.Bilingual },
    private val onModeChanged: ((ReplyTranslationMode) -> Unit)? = null,
    private val sleepMillis: suspend (Long) -> Unit = { delay(it) },
) {
    private val states = mutableStateMapOf<String, ReplyTranslationUiState>()
    private val runs = HashMap<String, ActiveRun>()

    private class ActiveRun(
        var hubId: String? = null,
        var cancelled: Boolean = false,
        var busyRetried: Boolean = false,
        var goneRestarts: Int = 0,
        var job: Job? = null,
    )

    fun stateOf(itemId: String, target: String): ReplyTranslationUiState? =
        states[itemId]?.takeIf { it.target == target }

    fun isVisible(itemId: String, target: String): Boolean = stateOf(itemId, target)?.visible == true

    fun visibleItemIds(target: String): Set<String> =
        states.entries.mapNotNullTo(linkedSetOf()) { (id, st) ->
            id.takeIf { st.target == target && st.visible }
        }

    /** Toggles translation for [itemId]: stops if running, hides if visible, otherwise starts or re-shows. */
    fun toggle(
        itemId: String,
        text: String,
        target: String,
        loadFullText: (suspend () -> String)? = null,
    ) {
        val current = stateOf(itemId, target)
        if (current != null) {
            if (current.running || current.visible || current.nothingToTranslate) {
                hide(itemId)
                return
            }
            show(itemId, text, target, loadFullText)
            return
        }
        show(itemId, text, target, loadFullText)
    }

    /** Shows translation for [itemId]; starts streaming if not already completed for [target]. */
    fun show(
        itemId: String,
        text: String,
        target: String,
        loadFullText: (suspend () -> String)? = null,
    ) {
        val existing = stateOf(itemId, target)
        val initialMode = if (existing?.everShown == true) existing.mode else defaultMode()
        val base = (existing ?: ReplyTranslationUiState(target = target, sourceText = text)).copy(
            shown = true,
            everShown = true,
            mode = initialMode,
            error = null,
        )
        states[itemId] = base
        if (base.phase != ReplyTranslationPhase.Done && !base.running) {
            startRun(itemId, text, target, loadFullText, busyRetried = false, goneRestarts = 0)
        }
    }

    /** Returns [itemId] to the original reply; cancels any running hub job immediately. */
    fun hide(itemId: String) {
        val current = states[itemId] ?: return
        if (current.running) {
            stop(itemId, keepShown = false)
        } else {
            states[itemId] = current.copy(shown = false, notice = null)
        }
    }

    /** Switches display mode between Bilingual and Translation only without re-requesting from the hub. */
    fun setMode(itemId: String, mode: ReplyTranslationMode) {
        val current = states[itemId] ?: return
        if (current.mode != mode) {
            states[itemId] = current.copy(mode = mode)
        }
        onModeChanged?.invoke(mode)
    }

    /** Stops an in-flight translation for [itemId] and notifies the hub to cancel the model call. */
    fun stop(itemId: String, keepShown: Boolean = false) {
        val run = runs.remove(itemId)
        if (run != null) {
            run.cancelled = true
            run.job?.cancel()
            run.hubId?.let(::cancelOnHub)
        }
        val current = states[itemId] ?: return
        val nextPhase = if (current.running) ReplyTranslationPhase.Stopped else current.phase
        states[itemId] = current.copy(
            phase = nextPhase,
            shown = keepShown && current.shown,
            blockStates = dropPartial(current.blockStates),
            notice = null,
        )
    }

    /** Cancels every active translation coroutine and notifies the hub when leaving the conversation. */
    fun cancelAll() {
        val ids = runs.keys.toList()
        for (id in ids) stop(id, keepShown = false)
    }

    /** Test/screenshot helper: injects a prebuilt state without contacting the hub. */
    internal fun seedForTesting(itemId: String, state: ReplyTranslationUiState) {
        states[itemId] = state
    }

    private fun startRun(
        itemId: String,
        text: String,
        target: String,
        loadFullText: (suspend () -> String)?,
        busyRetried: Boolean,
        goneRestarts: Int,
    ) {
        runs.remove(itemId)?.let { prev ->
            prev.cancelled = true
            prev.job?.cancel()
            prev.hubId?.let(::cancelOnHub)
        }
        val run = ActiveRun(busyRetried = busyRetried, goneRestarts = goneRestarts)
        runs[itemId] = run
        val current = states[itemId] ?: ReplyTranslationUiState(target = target, sourceText = text, shown = true, everShown = true, mode = defaultMode())
        states[itemId] = current.copy(
            phase = ReplyTranslationPhase.Starting,
            blockStates = dropPartial(current.blockStates),
            error = null,
            notice = null,
        )
        run.job = scope.launch {
            drive(itemId, run, text, target, loadFullText)
        }
    }

    private fun isLive(itemId: String, run: ActiveRun): Boolean =
        runs[itemId] === run && !run.cancelled

    private suspend fun drive(
        itemId: String,
        run: ActiveRun,
        fallbackText: String,
        target: String,
        loadFullText: (suspend () -> String)?,
    ) {
        try {
            val wholeText = if (loadFullText != null) loadFullText() else fallbackText
            if (!isLive(itemId, run)) return
            updateState(itemId) { it.copy(sourceText = wholeText) }

            var answer = transport.startReplyTranslation(wholeText, target)
            if (!isLive(itemId, run)) {
                answer.id?.takeIf { it.isNotEmpty() }?.let(::cancelOnHub)
                return
            }
            val jobId = answer.id?.takeIf { it.isNotEmpty() }
            if (jobId == null) {
                val legacyWhole = answer.text?.takeIf { it.isNotBlank() }
                if (legacyWhole == null) {
                    failRun(itemId, run, ReplyTranslationEvent(type = "error", error = defaultErrorText), wholeText, target, loadFullText)
                    return
                }
                finishRun(itemId, run) { it.copy(whole = legacyWhole) }
                return
            }
            run.hubId = jobId
            var cursor = 0
            var pollFailures = 0
            while (isLive(itemId, run)) {
                cursor = answer.next
                val terminal = applyEvents(itemId, answer.events)
                if (terminal != null) {
                    if (terminal.type == "done") {
                        finishRun(itemId, run)
                        return
                    }
                    failRun(itemId, run, terminal, wholeText, target, loadFullText)
                    return
                }
                try {
                    answer = transport.pollReplyTranslation(jobId, cursor)
                    pollFailures = 0
                    run.goneRestarts = 0
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Throwable) {
                    if (!isLive(itemId, run)) return
                    val coded = hubCodedFailure(error)
                    if (coded?.code == CODE_TRANSLATION_GONE || coded?.status == 404) {
                        if (run.goneRestarts < MAX_GONE_RESTARTS) {
                            startRun(itemId, wholeText, target, loadFullText = null, busyRetried = run.busyRetried, goneRestarts = run.goneRestarts + 1)
                            return
                        }
                        failRun(itemId, run, failureEvent(error), wholeText, target, loadFullText)
                        return
                    }
                    if (coded != null && (coded.status in 400..499 || coded.code in TERMINAL_ERROR_CODES)) {
                        failRun(itemId, run, failureEvent(error), wholeText, target, loadFullText)
                        return
                    }
                    pollFailures++
                    if (pollFailures > POLL_RETRIES) {
                        failRun(itemId, run, failureEvent(error), wholeText, target, loadFullText)
                        return
                    }
                    sleepMillis(POLL_RETRY_BASE_MS * pollFailures)
                    if (!isLive(itemId, run)) return
                    answer = ReplyTranslationAnswer(id = jobId, events = emptyList(), next = cursor)
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Throwable) {
            if (!isLive(itemId, run)) return
            failRun(itemId, run, failureEvent(error), fallbackText, target, loadFullText)
        }
    }

    private fun applyEvents(itemId: String, events: List<ReplyTranslationEvent>): ReplyTranslationEvent? {
        if (events.isEmpty()) return null
        var current = states[itemId] ?: return null
        var blocks = current.blocks
        var suffix = current.suffix
        var phase = current.phase
        var notice = current.notice
        val blockMap = LinkedHashMap(current.blockStates)
        var terminal: ReplyTranslationEvent? = null

        for (ev in events) {
            when (ev.type) {
                "start" -> {
                    val nextBlocks = ev.blocks.orEmpty()
                    val nextSuffix = ev.suffix.orEmpty()
                    if (!sameLayout(blocks, suffix, nextBlocks, nextSuffix)) {
                        val validIds = nextBlocks.mapTo(hashSetOf()) { it.id }
                        blockMap.keys.retainAll(validIds)
                    }
                    blocks = nextBlocks
                    suffix = nextSuffix
                    phase = ReplyTranslationPhase.Streaming
                }
                "delta" -> {
                    val id = ev.id
                    if (!id.isNullOrEmpty()) {
                        val prev = blockMap[id] ?: ReplyTranslationBlockState()
                        if (!prev.ended) {
                            blockMap[id] = prev.copy(text = prev.text + ev.text.orEmpty())
                        }
                    }
                    notice = null
                }
                "end" -> {
                    val id = ev.id
                    if (!id.isNullOrEmpty()) {
                        blockMap[id] = ReplyTranslationBlockState(
                            text = if (ev.kept) "" else ev.text.orEmpty(),
                            ended = true,
                            kept = ev.kept,
                        )
                    }
                    notice = null
                }
                "wait" -> {
                    notice = ev.error?.takeIf { it.isNotBlank() }
                }
                "done", "error" -> terminal = ev
            }
        }
        states[itemId] = current.copy(
            phase = phase,
            blocks = blocks,
            suffix = suffix,
            blockStates = blockMap.toMap(),
            notice = notice,
        )
        return terminal
    }

    private fun finishRun(
        itemId: String,
        run: ActiveRun,
        transform: (ReplyTranslationUiState) -> ReplyTranslationUiState = { it },
    ) {
        if (runs[itemId] === run) runs.remove(itemId)
        updateState(itemId) {
            transform(it).copy(phase = ReplyTranslationPhase.Done, notice = null, error = null)
        }
    }

    private suspend fun failRun(
        itemId: String,
        run: ActiveRun,
        ev: ReplyTranslationEvent,
        sourceText: String,
        target: String,
        loadFullText: (suspend () -> String)?,
    ) {
        if (ev.code == CODE_CANCELLED) {
            if (runs[itemId] === run) runs.remove(itemId)
            updateState(itemId) {
                it.copy(
                    phase = if (it.running) ReplyTranslationPhase.Stopped else it.phase,
                    blockStates = dropPartial(it.blockStates),
                    notice = null,
                )
            }
            return
        }
        val waitSec = if (ev.code == CODE_MODEL_BUSY) ev.retryAfter else null
        if (waitSec != null && waitSec in 0..BUSY_RETRY_MAX_SECONDS && !run.busyRetried) {
            run.busyRetried = true
            updateState(itemId) {
                it.copy(
                    phase = ReplyTranslationPhase.Starting,
                    blockStates = dropPartial(it.blockStates),
                    notice = ev.error?.takeIf { msg -> msg.isNotBlank() },
                )
            }
            sleepMillis(waitSec * 1_000L)
            if (!isLive(itemId, run)) return
            startRun(itemId, sourceText, target, loadFullText = null, busyRetried = true, goneRestarts = run.goneRestarts)
            return
        }
        if (runs[itemId] === run) runs.remove(itemId)
        val message = ev.error?.trim()?.takeIf { it.isNotEmpty() } ?: defaultErrorText
        updateState(itemId) {
            it.copy(
                phase = ReplyTranslationPhase.Failed,
                blockStates = dropPartial(it.blockStates),
                notice = null,
                error = message,
            )
        }
    }

    private fun failureEvent(error: Throwable): ReplyTranslationEvent {
        val coded = hubCodedFailure(error)
        return ReplyTranslationEvent(
            type = "error",
            code = coded?.code,
            error = error.message?.trim()?.takeIf { it.isNotEmpty() } ?: defaultErrorText,
            retryAfter = coded?.retryAfterSeconds?.toInt(),
        )
    }

    private fun cancelOnHub(hubId: String) {
        scope.launch {
            withContext(NonCancellable) {
                val _ = runCatching { transport.cancelReplyTranslation(hubId) }
            }
        }
    }

    private fun updateState(itemId: String, transform: (ReplyTranslationUiState) -> ReplyTranslationUiState) {
        states[itemId]?.let { states[itemId] = transform(it) }
    }

    private fun dropPartial(map: Map<String, ReplyTranslationBlockState>): Map<String, ReplyTranslationBlockState> {
        if (map.values.none { !it.ended && it.text.isNotEmpty() }) return map
        return map.mapValues { (_, st) -> if (st.ended) st else st.copy(text = "") }
    }

    private fun sameLayout(
        a: List<ReplyTranslationBlock>?,
        aSuffix: String,
        b: List<ReplyTranslationBlock>,
        bSuffix: String,
    ): Boolean = a != null && aSuffix == bSuffix && a == b

    companion object {
        const val BUSY_RETRY_MAX_SECONDS = 60
        const val POLL_RETRIES = 3
        const val MAX_GONE_RESTARTS = 3
        private const val POLL_RETRY_BASE_MS = 300L
        private const val CODE_CANCELLED = "cancelled"
        private const val CODE_MODEL_BUSY = "model_busy"
        private const val CODE_TRANSLATION_GONE = "translation_gone"
        private val TERMINAL_ERROR_CODES = setOf("model_busy", "model_quota", "model_refused", "internal", "cancelled")
    }
}

/**
 * Conversation-scoped reply translation host passed down through [LocalReplyTranslation].
 * Keeps [uiLocaleTag] (for `offersTranslation` button visibility per #21713) and [target] (for hub requests).
 */
@Stable
internal class ReplyTranslationHost(
    val manager: ReplyTranslationManager,
    val uiLocaleTag: String,
    val target: String,
) {
    fun stateOf(itemId: String): ReplyTranslationUiState? = manager.stateOf(itemId, target)

    fun isVisible(itemId: String): Boolean = manager.isVisible(itemId, target)

    fun visibleItemIds(): Set<String> = manager.visibleItemIds(target)

    fun offersInlineButton(item: Item): Boolean =
        ReplyLanguage.offersTranslation(item.textLang, uiLocaleTag) || stateOf(item.id)?.activeForFooter == true

    fun toggle(item: Item, targetMessage: MessageTarget, fullTextLoader: (suspend (Item) -> String)?) {
        val loader: (suspend () -> String)? = if (item.fullSize != null && fullTextLoader != null) {
            { fullTextLoader(item) }
        } else null
        manager.toggle(item.id, targetMessage.raw.ifBlank { targetMessage.text }, target, loader)
    }

    fun setMode(itemId: String, mode: ReplyTranslationMode) = manager.setMode(itemId, mode)
}

/** Each finished exchange's last assistant reply item id (`chatUsage(items)` minus the live streaming answer). */
internal val LocalReplyAnswers = staticCompositionLocalOf<Set<String>> { emptySet() }

/** Conversation-scoped reply translation host; null when no translation transport is attached (e.g. demo mode). */
internal val LocalReplyTranslation = staticCompositionLocalOf<ReplyTranslationHost?> { null }

/** Computes the set of finished exchange last-reply item IDs that are eligible for reply translation (#21713). */
@Composable
internal fun rememberReplyAnswers(items: List<Item>, hideAnswerId: String?): Set<String> =
    remember(items, hideAnswerId) {
        chatUsage(items).mapNotNullTo(linkedSetOf()) { exchange ->
            exchange.answerId?.takeIf { it != hideAnswerId }
        }
    }

/** Builds and cleans up a conversation-scoped [ReplyTranslationHost] bound to the chat's owning hub transport. */
@Composable
internal fun rememberReplyTranslationHost(
    transport: TranslationTransport?,
    preferredTarget: String?,
    defaultMode: ReplyTranslationMode,
    onModeChanged: ((ReplyTranslationMode) -> Unit)?,
): ReplyTranslationHost? {
    if (transport == null) return null
    val scope = rememberCoroutineScope()
    val defaultError = stringResource(R.string.chat_translation_failed)
    val latestMode = rememberUpdatedState(defaultMode)
    val latestOnModeChanged = rememberUpdatedState(onModeChanged)
    val manager = remember(transport, scope, defaultError) {
        ReplyTranslationManager(
            transport = transport,
            scope = scope,
            defaultErrorText = defaultError,
            defaultMode = { latestMode.value },
            onModeChanged = { latestOnModeChanged.value?.invoke(it) },
        )
    }
    DisposableEffect(manager) {
        onDispose { manager.cancelAll() }
    }
    val uiLocaleTag = currentLocale.toLanguageTag()
    val target = remember(preferredTarget, uiLocaleTag) {
        ReplyLanguage.resolveTarget(preferredTarget, uiLocaleTag)
    }
    return remember(manager, uiLocaleTag, target) {
        ReplyTranslationHost(manager = manager, uiLocaleTag = uiLocaleTag, target = target)
    }
}
