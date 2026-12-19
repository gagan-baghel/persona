package persona.module.voice

import android.media.MediaCodec
import android.media.MediaFormat
import android.os.Build
import android.util.Log
import android.view.Surface
import java.nio.ByteBuffer
import java.util.concurrent.Executors
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

/**
 * One decoded video output buffer held by [VoiceAvatarSchedule] until the audio playout clock
 * reaches its `pts_us` (or discarded immediately if late, hidden by `clear(gen)`, or without a valid Surface).
 */
internal interface DecodedVideoBuffer {
    /** Whether a valid rendering Surface is currently attached for this buffer. */
    val hasSurface: Boolean

    /** Renders the decoded picture onto its attached Surface; returns true iff actually rendered. */
    fun render(): Boolean

    /** Releases the decoded output buffer without displaying it (idempotent). */
    fun discard()
}

/**
 * Callbacks emitted by a [VoiceAvatarVideoDecoder] as H.264 access units are decoded.
 * All callbacks may run on the decoder's worker thread; consumers must be thread-safe.
 */
internal interface VoiceAvatarDecoderCallbacks {
    /**
     * Called for every decoded output frame (even when hidden or without a Surface, so stall timers know
     * the stream is alive). Ownership of [buffer] transfers to the callee, which must call either
     * [DecodedVideoBuffer.render] or [DecodedVideoBuffer.discard].
     */
    fun onDecodedBuffer(stamp: VoiceMediaStamp, size: VoiceAvatarVideoSize?, buffer: DecodedVideoBuffer)

    /** Called when the decoded video dimensions become known or change at a keyframe. */
    fun onVideoSize(size: VoiceAvatarVideoSize)
}

/** Abstraction for H.264 Annex-B decoding so JVM tests can substitute a deterministic fake decoder. */
internal interface VoiceAvatarVideoDecoder {
    fun attachSurface(surface: Surface?)
    fun decode(unit: VoiceAvatarAccessUnit)
    fun reset()
    fun close()
}

/**
 * Platform hardware H.264 Annex-B decoder backed by [MediaCodec] (`video/avc`) on a dedicated single-thread
 * worker (docs/assistant/voice.md §5.13).
 *
 * - Starts decoding at a keyframe carrying SPS + PPS (reconfiguring whenever SPS/PPS changes).
 * - Feeds every access unit in the run to `MediaCodec` even while hidden (e.g. cut by `clear(gen)` or during
 *   PCM fallback) so H.264 inter-frame prediction stays intact.
 * - Hands each decoded output buffer to [VoiceAvatarDecoderCallbacks.onDecodedBuffer] wrapped as a
 *   [DecodedVideoBuffer] carrying [DecodedVideoBuffer.hasSurface], so [VoiceAvatarSchedule] can release it
 *   to the attached [Surface] at the exact audio playhead time or discard it without displaying.
 */
internal class AndroidH264AvatarDecoder(
    private val callbacks: VoiceAvatarDecoderCallbacks,
    initialSize: VoiceAvatarVideoSize? = null,
) : VoiceAvatarVideoDecoder {
    private val executor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "voice-avatar-h264").apply { isDaemon = true }
    }
    private val closed = AtomicBoolean(false)
    private val pendingStamps = LinkedBlockingQueue<VoiceMediaStamp>()
    private val codecLock = Any()
    private val codecEpoch = AtomicLong(0L)

    // Accessed on executor thread; codec / surface reads guarded by codecLock for cross-thread buffer release.
    @Volatile private var surface: Surface? = null
    private var codec: MediaCodec? = null
    private var currentSps: ByteArray? = null
    private var currentPps: ByteArray? = null
    private var waitingForKey = true
    private var outputSize: VoiceAvatarVideoSize? = initialSize
    private var failures = 0

    override fun attachSurface(surface: Surface?) {
        if (closed.get()) return
        executor.execute {
            if (closed.get()) return@execute
            if (this.surface === surface) return@execute
            this.surface = surface
            val active = synchronized(codecLock) { codec } ?: return@execute
            if (surface != null && surface.isValid) {
                try {
                    synchronized(codecLock) {
                        if (codec === active) active.setOutputSurface(surface)
                    }
                } catch (_: Exception) {
                    // Surface change rejected by this codec: rebuild on the next keyframe.
                    releaseCodec()
                    waitingForKey = true
                }
            } else {
                // Keep decoding off-surface until a surface returns: rebuild at next keyframe if needed.
                releaseCodec()
                waitingForKey = true
            }
        }
    }

    override fun decode(unit: VoiceAvatarAccessUnit) {
        if (closed.get()) return
        executor.execute {
            if (closed.get()) return@execute
            decodeOnWorker(unit)
        }
    }

    override fun reset() {
        if (closed.get()) return
        executor.execute {
            if (closed.get()) return@execute
            waitingForKey = true
            pendingStamps.clear()
            synchronized(codecLock) {
                val active = codec ?: return@synchronized
                codecEpoch.incrementAndGet()
                try {
                    active.flush()
                } catch (_: Exception) {
                    releaseCodecLocked()
                }
            }
        }
    }

    override fun close() {
        if (!closed.compareAndSet(false, true)) return
        executor.execute {
            pendingStamps.clear()
            releaseCodec()
            surface = null
        }
        executor.shutdown()
        val _ = runCatching { executor.awaitTermination(300, TimeUnit.MILLISECONDS) }
    }

    private fun decodeOnWorker(unit: VoiceAvatarAccessUnit) {
        val nals = H264AnnexB.splitNalUnits(unit.annexB)
        if (nals.isEmpty()) return

        val foundSets = H264AnnexB.parameterSets(nals)
        val setsChanged = foundSets != null &&
            (!foundSets.first.contentEquals(currentSps) || !foundSets.second.contentEquals(currentPps))
        if (setsChanged) {
            currentSps = foundSets.first
            currentPps = foundSets.second
            releaseCodec()
            waitingForKey = true
        }

        val isKey = unit.keyframe || H264AnnexB.hasIdr(nals)
        if (waitingForKey) {
            if (!isKey || currentSps == null || currentPps == null) return
            waitingForKey = false
        }

        val active = ensureCodec() ?: run {
            waitingForKey = true
            return
        }

        val payload = H264AnnexB.stripAud(nals)
        if (payload.isEmpty()) return

        try {
            val inIndex = active.dequeueInputBuffer(INPUT_TIMEOUT_US)
            if (inIndex < 0) {
                drainOutput(active)
                val retry = active.dequeueInputBuffer(INPUT_TIMEOUT_US)
                if (retry < 0) {
                    recordFailure("input full")
                    return
                }
                queueInput(active, retry, payload, unit.stamp, isKey)
            } else {
                queueInput(active, inIndex, payload, unit.stamp, isKey)
            }
            drainOutput(active)
        } catch (error: Exception) {
            recordFailure(error.javaClass.simpleName)
            releaseCodec()
            waitingForKey = true
        }
    }

    private fun queueInput(codec: MediaCodec, index: Int, payload: ByteArray, stamp: VoiceMediaStamp, isKey: Boolean) {
        val buf = codec.getInputBuffer(index) ?: return
        buf.clear()
        if (payload.size > buf.capacity()) {
            recordFailure("payload>${buf.capacity()}")
            return
        }
        buf.put(payload)
        pendingStamps.offer(stamp)
        val flags = if (isKey) MediaCodec.BUFFER_FLAG_KEY_FRAME else 0
        codec.queueInputBuffer(index, 0, payload.size, stamp.ptsUs.coerceAtLeast(0L), flags)
    }

    private fun drainOutput(active: MediaCodec) {
        val info = MediaCodec.BufferInfo()
        val activeEpoch = codecEpoch.get()
        while (!closed.get()) {
            val outIndex = active.dequeueOutputBuffer(info, OUTPUT_TIMEOUT_US)
            when {
                outIndex >= 0 -> {
                    val stamp = takeStamp(info.presentationTimeUs)
                    if (stamp == null) {
                        releaseOutputSafe(active, activeEpoch, outIndex, render = false)
                    } else {
                        val handle = MediaCodecOutputBuffer(active, activeEpoch, outIndex)
                        callbacks.onDecodedBuffer(stamp, outputSize, handle)
                    }
                }
                outIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val size = parseOutputSize(active.outputFormat)
                    if (size != null && size != outputSize) {
                        outputSize = size
                        callbacks.onVideoSize(size)
                    }
                }
                else -> break
            }
        }
    }

    private inner class MediaCodecOutputBuffer(
        private val owner: MediaCodec,
        private val epoch: Long,
        private val index: Int,
    ) : DecodedVideoBuffer {
        private val released = AtomicBoolean(false)

        override val hasSurface: Boolean
            get() = !closed.get() && codecEpoch.get() == epoch && surface?.isValid == true

        override fun render(): Boolean {
            if (!released.compareAndSet(false, true)) return false
            return releaseOutputSafe(owner, epoch, index, render = true)
        }

        override fun discard() {
            if (!released.compareAndSet(false, true)) return
            releaseOutputSafe(owner, epoch, index, render = false)
        }
    }

    private fun releaseOutputSafe(owner: MediaCodec, epoch: Long, index: Int, render: Boolean): Boolean =
        synchronized(codecLock) {
            if (closed.get() || codec !== owner || codecEpoch.get() != epoch) return false
            val canRender = render && surface?.isValid == true
            try {
                owner.releaseOutputBuffer(index, canRender)
                canRender
            } catch (_: Exception) {
                false
            }
        }

    private fun takeStamp(ptsUs: Long): VoiceMediaStamp? {
        val exact = pendingStamps.firstOrNull { it.ptsUs == ptsUs }
        if (exact != null) {
            pendingStamps.remove(exact)
            return exact
        }
        return pendingStamps.poll()
    }

    private fun ensureCodec(): MediaCodec? {
        synchronized(codecLock) { codec }?.let { return it }
        val sps = currentSps ?: return null
        val pps = currentPps ?: return null
        val width = outputSize?.width ?: DEFAULT_WIDTH
        val height = outputSize?.height ?: DEFAULT_HEIGHT
        return try {
            val format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, width, height).apply {
                setByteBuffer("csd-0", ByteBuffer.wrap(H264AnnexB.withStartCode(sps)))
                setByteBuffer("csd-1", ByteBuffer.wrap(H264AnnexB.withStartCode(pps)))
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
                }
            }
            val created = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC)
            val targetSurface = surface?.takeIf { it.isValid }
            created.configure(format, targetSurface, null, 0)
            created.start()
            synchronized(codecLock) {
                codecEpoch.incrementAndGet()
                codec = created
            }
            created
        } catch (error: Exception) {
            recordFailure("init:${error.javaClass.simpleName}")
            null
        }
    }

    private fun parseOutputSize(format: MediaFormat): VoiceAvatarVideoSize? {
        val width = if (format.containsKey("crop-left") && format.containsKey("crop-right")) {
            format.getInteger("crop-right") - format.getInteger("crop-left") + 1
        } else if (format.containsKey(MediaFormat.KEY_WIDTH)) {
            format.getInteger(MediaFormat.KEY_WIDTH)
        } else {
            0
        }
        val height = if (format.containsKey("crop-top") && format.containsKey("crop-bottom")) {
            format.getInteger("crop-bottom") - format.getInteger("crop-top") + 1
        } else if (format.containsKey(MediaFormat.KEY_HEIGHT)) {
            format.getInteger(MediaFormat.KEY_HEIGHT)
        } else {
            0
        }
        return if (width > 0 && height > 0) VoiceAvatarVideoSize(width, height) else null
    }

    private fun releaseCodec() = synchronized(codecLock) {
        releaseCodecLocked()
    }

    private fun releaseCodecLocked() {
        val active = codec ?: return
        codecEpoch.incrementAndGet()
        codec = null
        pendingStamps.clear()
        val _ = runCatching { active.stop() }
        val _ = runCatching { active.release() }
    }

    private fun recordFailure(why: String) {
        failures++
        if (failures % 50 == 1) {
            Log.w(TAG, "avatar h264 decode error ($why, $failures so far); waiting for keyframe")
        }
    }

    companion object {
        private const val TAG = "PersonaVoice"
        private const val DEFAULT_WIDTH = 512
        private const val DEFAULT_HEIGHT = 512
        private const val INPUT_TIMEOUT_US = 10_000L
        private const val OUTPUT_TIMEOUT_US = 0L
    }
}
