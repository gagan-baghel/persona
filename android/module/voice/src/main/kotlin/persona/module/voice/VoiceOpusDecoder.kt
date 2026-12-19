package persona.module.voice

import android.media.MediaCodec
import android.media.MediaFormat
import android.util.Log
import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.min
import kotlin.math.roundToInt

/**
 * Decoded Opus audio chunk ready for [VoiceAudio.playTimed], with optional leading silence bytes
 * generated to fill intra-reply DTX gaps in `pts_us` (docs/assistant/voice.md §5.13).
 */
internal data class DecodedOpusAudio(
    val silencePcm: ByteArray,
    val pcm: ByteArray,
    val stamp: VoiceMediaStamp,
)

/** Abstraction for Opus packet decoding so JVM tests can substitute a fake decoder. */
internal interface OpusAudioDecoder {
    fun decode(packet: VoiceOpusPacket): DecodedOpusAudio?
    fun reset()
    fun close()
}

/**
 * Tracks intra-reply `pts_us` continuity across Opus packets: within one reply (`gen`), a gap longer than
 * [GAP_TOLERANCE_US] (DTX silence) produces zero PCM16 bytes at [outputRate] so lip-sync stays on timeline.
 * Pure Kotlin for deterministic unit testing.
 */
internal class OpusGapTracker(private val outputRate: Int) {
    private var expectedGen: Long? = null
    private var expectedNextPtsUs: Long = 0L

    /**
     * Computes how many silence bytes should precede a packet at [stamp] whose decoded PCM is [pcmBytes] long,
     * and advances the expected end timestamp. Returns 0 when starting a new reply or within jitter tolerance.
     */
    fun silenceBytesBefore(stamp: VoiceMediaStamp, pcmBytes: Int): Int {
        val sampleCount = pcmBytes / 2
        val durationUs = if (outputRate > 0) (sampleCount.toLong() * 1_000_000L) / outputRate else 0L
        val silenceBytes = if (expectedGen == stamp.gen) {
            val gapUs = stamp.ptsUs - expectedNextPtsUs
            if (gapUs > GAP_TOLERANCE_US) {
                val clampedUs = min(gapUs, MAX_GAP_FILL_US)
                val samples = ((clampedUs * outputRate) / 1_000_000L).toInt().coerceAtLeast(0)
                samples * 2
            } else {
                0
            }
        } else {
            0
        }
        expectedGen = stamp.gen
        expectedNextPtsUs = stamp.ptsUs + durationUs
        return silenceBytes
    }

    fun isNewReply(gen: Long): Boolean = expectedGen != null && expectedGen != gen

    fun reset() {
        expectedGen = null
        expectedNextPtsUs = 0L
    }

    companion object {
        /** Gaps up to 30 ms are normal packet jitter and need no silence insertion. */
        const val GAP_TOLERANCE_US = 30_000L

        /** Cap a single silence fill to 2 s to guard against malformed timestamps. */
        const val MAX_GAP_FILL_US = 2_000_000L
    }
}

/** Linearly resamples mono PCM16LE audio from [fromRate] Hz to [toRate] Hz. */
internal fun resamplePcm16Mono(pcm: ByteArray, fromRate: Int, toRate: Int): ByteArray {
    if (pcm.size < 2 || fromRate <= 0 || toRate <= 0 || fromRate == toRate) return pcm
    val inSamples = pcm.size / 2
    val outSamples = ((inSamples.toLong() * toRate) / fromRate).toInt().coerceAtLeast(1)
    val out = ByteArray(outSamples * 2)
    val ratio = fromRate.toDouble() / toRate.toDouble()
    for (i in 0 until outSamples) {
        val srcPos = i * ratio
        val idx0 = srcPos.toInt().coerceIn(0, inSamples - 1)
        val idx1 = (idx0 + 1).coerceAtMost(inSamples - 1)
        val frac = srcPos - idx0
        val s0 = readLittleEndianShort(pcm, idx0 * 2)
        val s1 = readLittleEndianShort(pcm, idx1 * 2)
        val mixed = (s0 + (s1 - s0) * frac).roundToInt().coerceIn(Short.MIN_VALUE.toInt(), Short.MAX_VALUE.toInt())
        out[i * 2] = (mixed and 0xFF).toByte()
        out[i * 2 + 1] = ((mixed shr 8) and 0xFF).toByte()
    }
    return out
}

private fun readLittleEndianShort(bytes: ByteArray, offset: Int): Int {
    val lo = bytes[offset].toInt() and 0xFF
    val hi = bytes[offset + 1].toInt()
    return (hi shl 8) or lo
}

/** Builds RFC 7845 19-byte OpusHead CSD-0 required by Android's `MediaCodec` Opus decoder. */
internal fun opusHeadCsd(sampleRate: Int = 48_000, channels: Int = 1, preSkip: Int = 0): ByteArray =
    ByteBuffer.allocate(19).order(ByteOrder.LITTLE_ENDIAN).apply {
        put("OpusHead".toByteArray(Charsets.US_ASCII))
        put(1.toByte()) // version
        put(channels.toByte())
        putShort(preSkip.toShort())
        putInt(sampleRate)
        putShort(0.toShort()) // output gain
        put(0.toByte()) // channel mapping family 0 (mono/stereo)
    }.array()

/** Builds an 8-byte little-endian nanosecond buffer for Android MediaCodec Opus CSD-1 / CSD-2. */
internal fun opusNsCsd(nanos: Long): ByteArray =
    ByteBuffer.allocate(8).order(ByteOrder.LITTLE_ENDIAN).putLong(nanos).array()

/**
 * Android platform Opus decoder backed by [MediaCodec] (`audio/opus`, available since API 21, minSdk is 30).
 * Decodes 48 kHz mono Opus packets to PCM16LE, resamples to the call's [outputRate], and tracks DTX gaps
 * via [OpusGapTracker] so audio feeds directly into [AndroidVoiceAudio]'s existing `AudioTrack`.
 */
internal class AndroidOpusDecoder(private val outputRate: Int) : OpusAudioDecoder {
    private val lock = Any()
    private val gapTracker = OpusGapTracker(outputRate)
    private var codec: MediaCodec? = null
    private var decodedRate = OPUS_RATE
    private var decodedChannels = OPUS_CHANNELS
    private var closed = false
    private var failures = 0

    override fun decode(packet: VoiceOpusPacket): DecodedOpusAudio? = synchronized(lock) {
        if (closed || packet.data.isEmpty()) return null
        if (gapTracker.isNewReply(packet.stamp.gen)) {
            flushCodec()
        }
        val active = ensureCodec() ?: return null
        return try {
            val inIndex = active.dequeueInputBuffer(INPUT_TIMEOUT_US)
            if (inIndex < 0) {
                recordFailure("no input buffer")
                return null
            }
            val inBuf = active.getInputBuffer(inIndex) ?: return null
            inBuf.clear()
            inBuf.put(packet.data)
            active.queueInputBuffer(inIndex, 0, packet.data.size, packet.stamp.ptsUs.coerceAtLeast(0L), 0)

            val raw = drainOutput(active)
            if (raw.isEmpty()) return null
            val mono = downmixToMono(raw, decodedChannels)
            val resampled = resamplePcm16Mono(mono, decodedRate, outputRate)
            val silenceBytes = gapTracker.silenceBytesBefore(packet.stamp, resampled.size)
            DecodedOpusAudio(
                silencePcm = if (silenceBytes > 0) ByteArray(silenceBytes) else EmptyBytes,
                pcm = resampled,
                stamp = packet.stamp,
            )
        } catch (error: Exception) {
            recordFailure(error.javaClass.simpleName)
            releaseCodec()
            null
        }
    }

    override fun reset() = synchronized(lock) {
        gapTracker.reset()
        flushCodec()
    }

    override fun close() = synchronized(lock) {
        closed = true
        gapTracker.reset()
        releaseCodec()
    }

    private fun ensureCodec(): MediaCodec? {
        codec?.let { return it }
        return try {
            val format = MediaFormat.createAudioFormat(MediaFormat.MIMETYPE_AUDIO_OPUS, OPUS_RATE, OPUS_CHANNELS).apply {
                setByteBuffer("csd-0", ByteBuffer.wrap(opusHeadCsd(OPUS_RATE, OPUS_CHANNELS)))
                setByteBuffer("csd-1", ByteBuffer.wrap(opusNsCsd(0L)))
                setByteBuffer("csd-2", ByteBuffer.wrap(opusNsCsd(SEEK_PREROLL_NS)))
            }
            val created = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_AUDIO_OPUS)
            created.configure(format, null, null, 0)
            created.start()
            decodedRate = OPUS_RATE
            decodedChannels = OPUS_CHANNELS
            codec = created
            created
        } catch (error: Exception) {
            recordFailure("init:${error.javaClass.simpleName}")
            null
        }
    }

    private fun drainOutput(active: MediaCodec): ByteArray {
        val info = MediaCodec.BufferInfo()
        val collected = ByteArrayOutputStream()
        var timeout = FIRST_OUTPUT_TIMEOUT_US
        while (true) {
            val outIndex = active.dequeueOutputBuffer(info, timeout)
            when {
                outIndex >= 0 -> {
                    val outBuf = active.getOutputBuffer(outIndex)
                    if (outBuf != null && info.size > 0) {
                        val copy = ByteArray(info.size)
                        outBuf.position(info.offset)
                        outBuf.limit(info.offset + info.size)
                        outBuf.get(copy)
                        collected.write(copy)
                    }
                    active.releaseOutputBuffer(outIndex, false)
                    timeout = NEXT_OUTPUT_TIMEOUT_US
                }
                outIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val fmt = active.outputFormat
                    decodedRate = fmt.getInteger(MediaFormat.KEY_SAMPLE_RATE, OPUS_RATE)
                    decodedChannels = fmt.getInteger(MediaFormat.KEY_CHANNEL_COUNT, OPUS_CHANNELS)
                }
                else -> break
            }
        }
        return collected.toByteArray()
    }

    private fun downmixToMono(pcm: ByteArray, channels: Int): ByteArray {
        if (channels <= 1 || pcm.size < 2) return pcm
        val frameSize = channels * 2
        val frames = pcm.size / frameSize
        val mono = ByteArray(frames * 2)
        for (i in 0 until frames) {
            val src = i * frameSize
            mono[i * 2] = pcm[src]
            mono[i * 2 + 1] = pcm[src + 1]
        }
        return mono
    }

    private fun flushCodec() {
        val active = codec ?: return
        try {
            active.flush()
        } catch (_: Exception) {
            releaseCodec()
        }
    }

    private fun releaseCodec() {
        val active = codec ?: return
        codec = null
        val _ = runCatching { active.stop() }
        val _ = runCatching { active.release() }
    }

    private fun recordFailure(why: String) {
        failures++
        if (failures % 100 == 1) {
            Log.w(TAG, "avatar opus decode error ($why, $failures so far)")
        }
    }

    companion object {
        private const val TAG = "PersonaVoice"
        const val OPUS_RATE = 48_000
        const val OPUS_CHANNELS = 1
        private const val SEEK_PREROLL_NS = 80_000_000L
        private const val INPUT_TIMEOUT_US = 10_000L
        private const val FIRST_OUTPUT_TIMEOUT_US = 15_000L
        private const val NEXT_OUTPUT_TIMEOUT_US = 0L
        private val EmptyBytes = ByteArray(0)
    }
}
