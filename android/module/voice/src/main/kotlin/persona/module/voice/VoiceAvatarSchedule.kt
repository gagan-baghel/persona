package persona.module.voice

import kotlin.math.max
import kotlin.math.min

/**
 * Selects which decoded avatar video frame should be displayed at any instant against the voice playout clock
 * (docs/assistant/voice.md §5.13; aligned with iOS `VoiceAvatarSchedule.swift` and Web `avatar-schedule.ts`).
 *
 * - While avatar Opus audio plays, frames follow the audio playhead (`pts_us`): frames more than [LATE_US] behind
 *   are dropped, frames ahead wait.
 * - Between replies, an idle clock tracks real time [IDLE_LAG_US] behind the newest frame, catching up if drift
 *   exceeds [CATCH_UP_US], and holding short of an arrived reply's first audio until that audio starts playing.
 * - On `clear(gen=N)`, raises [cut] to at least `N`, drops queued frames whose `gen != 0 && gen <= cut`, and
 *   rejects late-arriving frames of cut generations while allowing idle frames (`gen == 0`) immediately.
 */
internal class VoiceAvatarSchedule<P>(
    private val maxPictures: Int = PICTURES_MOST,
    private val onDiscard: (P) -> Unit = {},
) {

    data class Entry<P>(val stamp: VoiceMediaStamp, val picture: P)

    sealed interface Clock {
        data class Voice(val stamp: VoiceMediaStamp) : Clock
        data class Idle(val ptsUs: Long) : Clock
        data object None : Clock
    }

    data class Decision<P>(
        val show: Entry<P>?,
        val dropped: Int,
        val clock: Clock,
    )

    private val queue = ArrayDeque<Entry<P>>()

    /** Highest reply generation cut by `clear`; non-zero generations <= [cut] are dropped/hidden. */
    var cut: Long = 0L
        private set

    /** Highest reply generation seen in audio or video; used when `clear` omits `gen`. */
    var newestGeneration: Long = 0L
        private set

    /** First stamp of a reply whose Opus audio arrived before playout began. */
    var awaiting: VoiceMediaStamp? = null
        private set

    private var awaitingSinceMs: Long = 0L
    private var heardGeneration: Long? = null
    private var idlePtsUs: Long? = null
    private var idleAtMs: Long = 0L
    private var newestPtsUs: Long? = null

    /** Stamp of the frame most recently selected to show. */
    var shown: VoiceMediaStamp? = null
        private set

    val pendingCount: Int get() = queue.size

    /** Whether [gen] is hidden/dropped under the current clear watermark (`gen != 0 && gen <= cut`). */
    fun isCut(gen: Long): Boolean = gen != VoiceAvatarWire.IDLE_GEN && gen <= cut

    /**
     * Enqueues a decoded frame. Returns false (and discards [picture]) when its generation was cut by `clear`.
     * Note: callers must still feed cut H.264 access units to the decoder before calling [add], so reference
     * frames remain intact for subsequent delta frames.
     */
    fun add(stamp: VoiceMediaStamp, picture: P): Boolean {
        if (stamp.gen != VoiceAvatarWire.IDLE_GEN) {
            if (stamp.gen <= cut) {
                onDiscard(picture)
                return false
            }
            if (stamp.gen > newestGeneration) newestGeneration = stamp.gen
        }
        val entry = Entry(stamp, picture)
        if (queue.isNotEmpty() && queue.last().stamp.ptsUs > stamp.ptsUs) {
            val list = queue.toMutableList()
            val idx = list.indexOfFirst { it.stamp.ptsUs > stamp.ptsUs }.let { if (it < 0) list.size else it }
            list.add(idx, entry)
            queue.clear()
            queue.addAll(list)
        } else {
            queue.addLast(entry)
        }
        while (queue.size > 1 && (queue.last().stamp.ptsUs - queue.first().stamp.ptsUs > AHEAD_MOST_US || queue.size > maxPictures)) {
            onDiscard(queue.removeFirst().picture)
        }
        newestPtsUs = newestPtsUs?.let { max(it, stamp.ptsUs) } ?: stamp.ptsUs
        return true
    }

    /** Notes that an Opus packet arrived before playout started so the idle clock holds just before it. */
    fun voiceArrived(stamp: VoiceMediaStamp, nowMs: Long) {
        if (stamp.gen == VoiceAvatarWire.IDLE_GEN || stamp.gen <= cut) return
        if (stamp.gen > newestGeneration) newestGeneration = stamp.gen
        if (stamp.gen == heardGeneration || awaiting != null) return
        awaiting = stamp
        awaitingSinceMs = nowMs
    }

    /**
     * Applies `clear(gen)`: raises [cut] to `max(cut, gen ?: newestGeneration)`, discards queued non-idle frames
     * with `gen <= cut`, and resets pending audio waits while keeping idle (`gen == 0`) frames.
     */
    fun clear(gen: Long?) {
        val target = gen ?: newestGeneration
        if (target > cut) cut = target
        val kept = ArrayList<Entry<P>>(queue.size)
        while (queue.isNotEmpty()) {
            val item = queue.removeFirst()
            if (item.stamp.gen == VoiceAvatarWire.IDLE_GEN || item.stamp.gen > cut) {
                kept.add(item)
            } else {
                onDiscard(item.picture)
            }
        }
        queue.addAll(kept)
        newestPtsUs = queue.lastOrNull()?.stamp?.ptsUs
        idlePtsUs = null
        awaiting = null
        heardGeneration = null
    }

    /** Clears buffered frames and clocks (e.g. socket reconnect or view hidden) while preserving [cut]. */
    fun reset() {
        while (queue.isNotEmpty()) onDiscard(queue.removeFirst().picture)
        awaiting = null
        idlePtsUs = null
        newestPtsUs = null
        shown = null
        heardGeneration = null
    }

    /** Full reset for a new `/ws` call connection (generations start from 1 again). */
    fun resetAll() {
        reset()
        cut = 0L
        newestGeneration = 0L
    }

    /** Picks the frame due at [nowMs] given the current audio playhead [voice] (null if no avatar audio plays). */
    fun next(voice: VoiceMediaStamp?, nowMs: Long): Decision<P> {
        val position: Long
        val clock: Clock
        if (voice != null && voice.gen > cut) {
            position = voice.ptsUs
            clock = Clock.Voice(voice)
            heardGeneration = voice.gen
            if (awaiting?.gen == voice.gen) awaiting = null
            idlePtsUs = voice.ptsUs
            idleAtMs = nowMs
        } else {
            val newest = newestPtsUs ?: return Decision(show = null, dropped = 0, clock = Clock.None)
            var at = idlePtsUs?.let { it + (nowMs - idleAtMs) * 1_000L } ?: (newest - IDLE_LAG_US)
            if (newest - at > CATCH_UP_US) at = newest - IDLE_LAG_US
            if (at - newest > LATE_US) at = newest
            val held = awaiting
            if (held != null && nowMs - awaitingSinceMs > HOLD_AT_MOST_MS) {
                awaiting = null
                heardGeneration = held.gen
            }
            awaiting?.let { at = min(at, it.ptsUs - 1L) }
            idlePtsUs = at
            idleAtMs = nowMs
            position = at
            clock = Clock.Idle(at)
        }

        val tooLate = position - LATE_US
        var dropped = 0
        var pick: Entry<P>? = null
        while (queue.isNotEmpty() && queue.first().stamp.ptsUs <= position) {
            val first = queue.removeFirst()
            if (first.stamp.ptsUs < tooLate) {
                onDiscard(first.picture)
                dropped++
                continue
            }
            if (pick != null) {
                onDiscard(pick.picture)
                dropped++
            }
            pick = first
        }
        if (pick == null) return Decision(show = null, dropped = dropped, clock = clock)
        shown = pick.stamp
        return Decision(show = pick, dropped = dropped, clock = clock)
    }

    companion object {
        const val LATE_US = 100_000L
        const val IDLE_LAG_US = 120_000L
        const val CATCH_UP_US = 300_000L
        const val HOLD_AT_MOST_MS = 2_000L
        const val AHEAD_MOST_US = 2_500_000L
        const val PICTURES_MOST = 120
    }
}
