package persona.feature.chat

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.AgentState
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.generated.AgentPhase
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.EmptyResponseGuards
import persona.core.domain.lines.ChatSnapshot as LinesSnapshot

/**
 * Post-working settle grace before surfacing "No response returned" (matching web `EMPTY_TURN_SETTLE_MS`),
 * so a final assistant reply written shortly after an idle status push never flashes an empty-response row.
 */
internal const val EMPTY_TURN_SETTLE_MILLIS = 1_000L
internal const val OPEN_TURNS_KEPT = 64
private const val MAX_CONFIRM_ATTEMPTS = 2

/** Stable key identifying one [ChatLine.EmptyResponse] line (`id|userId`, matching web `emptyResponseKey`). */
internal fun emptyResponseKey(line: ChatLine): String? =
    (line as? ChatLine.EmptyResponse)?.let { "${it.id}|${it.user.id}" }

/**
 * Keys of every [ChatLine.EmptyResponse] in [lines] whose user turn satisfies [isUnconfirmed]
 * (matching web `unconfirmedEmptyResponses`, PR #24712).
 */
internal fun unconfirmedEmptyResponses(
    lines: List<ChatLine>,
    isUnconfirmed: (userId: String) -> Boolean,
): List<String> = lines.mapNotNull { line ->
    val empty = line as? ChatLine.EmptyResponse ?: return@mapNotNull null
    if (isUnconfirmed(empty.user.id)) "${empty.id}|${empty.user.id}" else null
}

/** Filters out [ChatLine.EmptyResponse] lines whose key is in [keys], wherever they sit in the list. */
internal fun withoutEmptyResponses(lines: List<ChatLine>, keys: Set<String>): List<ChatLine> {
    if (keys.isEmpty()) return lines
    var removed = false
    val out = ArrayList<ChatLine>(lines.size)
    for (line in lines) {
        val key = emptyResponseKey(line)
        if (key != null && key in keys) {
            removed = true
        } else {
            out += line
        }
    }
    return if (removed) out else lines
}

/** Drops a trailing [ChatLine.EmptyResponse] while confirmation reread or settle grace is active. */
internal fun withoutTrailingEmptyResponse(lines: List<ChatLine>): List<ChatLine> =
    if (lines.lastOrNull() is ChatLine.EmptyResponse) lines.dropLast(1) else lines

internal fun lastSegmentUserId(projection: LinesSnapshot): String? {
    val lastLine = projection.lines.lastOrNull()
    if (lastLine is ChatLine.EmptyResponse) return lastLine.user.id
    return projection.turns.lastOrNull()?.users?.lastOrNull()?.item?.id
}

private fun rememberBounded(set: LinkedHashSet<String>, value: String) {
    if (value in set) return
    set.add(value)
    if (set.size > OPEN_TURNS_KEPT) {
        val oldest = set.iterator().next()
        set.remove(oldest)
    }
}

internal class EmptyVerifyState(var chat: String) {
    var activeAtEpoch: Long = -1L
    var wasWorking: Boolean = false
    var wasActiveOrDegraded: Boolean = false
    var episodeWorked: Boolean = false
    var episode: Int = 0
    val attempts = mutableMapOf<String, Int>()
    var inFlightKey: String? = null

    fun reset(chat: String) {
        this.chat = chat
        activeAtEpoch = -1L
        wasWorking = false
        wasActiveOrDegraded = false
        episodeWorked = false
        episode = 0
        attempts.clear()
        inFlightKey = null
    }
}

internal class OpenTurnsState(var chat: String) {
    val open = LinkedHashSet<String>()
    val shown = LinkedHashSet<String>()
    val done = LinkedHashSet<String>()
    var inFlight: Boolean = false

    fun reset(chat: String) {
        this.chat = chat
        open.clear()
        shown.clear()
        done.clear()
        inFlight = false
    }

    fun rememberOpen(userId: String) = rememberBounded(open, userId)
    fun rememberShown(userId: String) = rememberBounded(shown, userId)
    fun rememberDone(key: String) = rememberBounded(done, key)
}

private data class EmptyConfirmed(val chat: String, val key: String, val episode: Int, val epoch: Long)
private data class EmptyGraceDone(val chat: String, val key: String, val episode: Int)

/**
 * Aligns Android empty-response confirmation with web `ChatView.tsx` (PR #24712):
 *
 * 1. Before declaring a settled trailing turn "No response returned" after a live/degraded episode or live pushes,
 *    hides [ChatLine.EmptyResponse] and runs a bounded full-page reread (`repository.confirmLatest`) plus a 1s
 *    post-working settle grace.
 * 2. Remembers per chat the turns this page saw live or confirming at the end; if a subsequent message or background
 *    wake pushes that turn off the end before its reply lands, masks it wherever it sits until one bounded full-page
 *    reread + settle grace completes.
 * 3. Chats opened already idle perform zero extra rereads, and turns already shown empty are never re-queried.
 */
@Composable
internal fun rememberEmptyResponseConfirmation(
    key: SessionKey,
    repository: ChatRepository?,
    snapshot: ChatSnapshot,
    session: Session?,
    projection: LinesSnapshot,
    emptyGuards: EmptyResponseGuards,
    live: Boolean,
    detached: Boolean = false,
    outgoing: Int = 0,
    settleMillis: Long = EMPTY_TURN_SETTLE_MILLIS,
): LinesSnapshot {
    val chatScope = key.path
    val pageEpoch = snapshot.pageEpoch
    val verify = remember { EmptyVerifyState(chatScope) }
    val openTurns = remember { OpenTurnsState(chatScope) }
    var emptyConfirmed by remember { mutableStateOf<EmptyConfirmed?>(null) }
    var emptyGraceDone by remember { mutableStateOf<EmptyGraceDone?>(null) }
    var openTurnsChecked by remember { mutableIntStateOf(0) }

    if (verify.chat != chatScope) verify.reset(chatScope)
    if (openTurns.chat != chatScope) openTurns.reset(chatScope)

    val working = live ||
        session?.agentState == AgentState.Working ||
        session?.view?.phase == AgentPhase.Working ||
        session?.status == "working"
    val activeOrDegraded = !detached && (
        working ||
            emptyGuards.needsYou ||
            emptyGuards.statusUnknown ||
            emptyGuards.compacting ||
            emptyGuards.streaming ||
            snapshot.partial
        )
    if (working && !verify.wasWorking) {
        verify.attempts.clear()
    }
    verify.wasWorking = working
    if (activeOrDegraded) {
        if (!verify.wasActiveOrDegraded) {
            verify.episode += 1
            verify.episodeWorked = working
        } else if (working) {
            verify.episodeWorked = true
        }
        if (pageEpoch > verify.activeAtEpoch) verify.activeAtEpoch = pageEpoch
    } else if (verify.wasActiveOrDegraded && !snapshot.anchored && pageEpoch == 0L) {
        // Transitioned out of active/degraded before the initial authoritative page landed; confirm once it lands.
        verify.activeAtEpoch = maxOf(verify.activeAtEpoch, 1L)
    }
    verify.wasActiveOrDegraded = activeOrDegraded

    val settledTranscript = !detached && !working && outgoing == 0 && !emptyGuards.suppressesLatest
    val rawLast = projection.lines.lastOrNull()
    val emptyCandidateKey = if (settledTranscript && rawLast != null) emptyResponseKey(rawLast) else null
    val verifyEpisode = verify.episode
    val needsPageConfirm = emptyCandidateKey != null &&
        (pageEpoch <= verify.activeAtEpoch || snapshot.liveUpdatedAfterPage)
    val alreadyConfirmed = emptyCandidateKey != null &&
        emptyConfirmed?.let {
            it.chat == chatScope && it.key == emptyCandidateKey && it.episode == verifyEpisode && it.epoch == pageEpoch
        } == true
    val emptyAttempts = emptyCandidateKey?.let { verify.attempts[it] ?: 0 } ?: 0
    val needsConfirmRead = emptyCandidateKey != null &&
        repository != null &&
        needsPageConfirm &&
        !alreadyConfirmed &&
        (emptyAttempts < MAX_CONFIRM_ATTEMPTS || verify.inFlightKey == emptyCandidateKey)
    val needsEmptyGrace = emptyCandidateKey != null &&
        verify.episodeWorked &&
        repository != null &&
        emptyGraceDone?.let {
            it.chat == chatScope && it.key == emptyCandidateKey && it.episode == verifyEpisode
        } != true
    val confirmingEmpty = needsConfirmRead || needsEmptyGrace

    val lastTurn = projection.turns.lastOrNull()
    val rawLastUser = lastSegmentUserId(projection)
    val rawLastLive = lastTurn != null && (projection.liveTurnId == lastTurn.id || (working && lastTurn.answer == null))
    if (rawLastUser != null && !detached) {
        if (emptyCandidateKey != null && !confirmingEmpty) {
            openTurns.open.remove(rawLastUser)
            openTurns.rememberShown(rawLastUser)
        } else if ((rawLastLive || confirmingEmpty) && rawLastUser !in openTurns.shown) {
            openTurns.rememberOpen(rawLastUser)
        }
    }

    val rawLastKey = rawLast?.let(::emptyResponseKey)
    // Reading openTurnsChecked ensures recomposition once an in-flight superseded-turn check completes.
    val unconfirmedEmpty = if (detached || repository == null || openTurnsChecked < 0) {
        ""
    } else {
        unconfirmedEmptyResponses(projection.lines) { it in openTurns.open }
            .filter { candidate ->
                (outgoing > 0 || candidate != rawLastKey) &&
                    candidate != emptyCandidateKey &&
                    candidate !in openTurns.done
            }
            .joinToString("\n")
    }

    val currentConfirmLatest by rememberUpdatedState<suspend () -> Unit>({ repository?.confirmLatest(key) })
    val latestPageEpoch by rememberUpdatedState(pageEpoch)

    LaunchedEffect(needsConfirmRead, emptyCandidateKey, chatScope, verifyEpisode, pageEpoch) {
        if (!needsConfirmRead || emptyCandidateKey == null) return@LaunchedEffect
        if (verify.inFlightKey == emptyCandidateKey) return@LaunchedEffect
        val used = verify.attempts[emptyCandidateKey] ?: 0
        if (used >= MAX_CONFIRM_ATTEMPTS) return@LaunchedEffect
        verify.attempts[emptyCandidateKey] = used + 1
        verify.inFlightKey = emptyCandidateKey
        try {
            try {
                currentConfirmLatest()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                // Silent confirmation: never crash or surface retry banners on transient errors.
            }
            if (verify.chat == chatScope) {
                emptyConfirmed = EmptyConfirmed(chatScope, emptyCandidateKey, verifyEpisode, latestPageEpoch)
            }
        } finally {
            if (verify.inFlightKey == emptyCandidateKey) verify.inFlightKey = null
        }
    }

    LaunchedEffect(needsEmptyGrace, emptyCandidateKey, chatScope, verifyEpisode, settleMillis) {
        if (!needsEmptyGrace || emptyCandidateKey == null) return@LaunchedEffect
        delay(settleMillis)
        if (verify.chat == chatScope) {
            emptyGraceDone = EmptyGraceDone(chatScope, emptyCandidateKey, verifyEpisode)
        }
    }

    LaunchedEffect(unconfirmedEmpty, openTurns, settleMillis) {
        if (unconfirmedEmpty.isEmpty() || openTurns.inFlight) return@LaunchedEffect
        openTurns.inFlight = true
        val keys = unconfirmedEmpty.split("\n")
        try {
            coroutineScope {
                val read = launch {
                    try {
                        currentConfirmLatest()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (_: Exception) {
                        // Silent confirmation: settle grace still bounds when the empty row appears.
                    }
                }
                delay(settleMillis)
                read.join()
            }
            if (openTurns.chat == chatScope) {
                for (candidate in keys) openTurns.rememberDone(candidate)
                openTurnsChecked++
            }
        } finally {
            openTurns.inFlight = false
        }
    }

    return remember(projection, confirmingEmpty, unconfirmedEmpty) {
        val masked = if (unconfirmedEmpty.isEmpty()) projection.lines
        else withoutEmptyResponses(projection.lines, unconfirmedEmpty.split("\n").toSet())
        val finalLines = if (confirmingEmpty) withoutTrailingEmptyResponse(masked) else masked
        if (finalLines === projection.lines) projection else projection.copy(lines = finalLines)
    }
}
