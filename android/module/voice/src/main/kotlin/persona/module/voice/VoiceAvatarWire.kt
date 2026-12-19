package persona.module.voice

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.put

// The voice avatar on the app's side of the wire (docs/assistant/voice.md §5.13):
// what `start` offers, `ready.avatar` and `avatar` frames, typed binary frames on `/ws`
// (`0x01` PCM16, `0x02` Opus) and `/avatar/ws` (`0x11` H.264 Annex-B), and H.264 NAL helpers.
// Pure Kotlin so unit tests run directly on the JVM.

internal object VoiceAvatarWire {
    const val FEATURE = "avatar"
    const val VIDEO_H264 = "h264"
    const val AUDIO_OPUS = "opus"

    const val FRAME_PCM: Byte = 0x01
    const val FRAME_OPUS: Byte = 0x02
    const val FRAME_H264: Byte = 0x11

    const val VIDEO_KEYFRAME_FLAG = 0x01
    const val AUDIO_HEADER_SIZE = 13
    const val VIDEO_HEADER_SIZE = 14
    const val IDLE_GEN = 0L

    /** Maximum valid uint32 generation value. */
    const val MAX_GEN = 0xFFFF_FFFFL

    private const val MAX_POSTER_VERSION_LEN = 64

    /**
     * Sanitizes a poster version (16 hex digits today; up to 64 ASCII letters, digits, `_`, `-`).
     * Anything else is treated as no poster.
     */
    fun posterVersion(text: String?): String? {
        if (text.isNullOrEmpty() || text.length > MAX_POSTER_VERSION_LEN) return null
        for (c in text) {
            val ok = (c in '0'..'9') || (c in 'a'..'z') || (c in 'A'..'Z') || c == '_' || c == '-'
            if (!ok) return null
        }
        return text
    }

    /** Parses one extension -> app binary frame on `/ws` when the call negotiated `avatar`. */
    fun parseAudioFrame(frame: ByteArray): AvatarAudioFrame {
        if (frame.isEmpty()) return AvatarAudioFrame.Unknown
        return when (frame[0]) {
            FRAME_PCM -> AvatarAudioFrame.Pcm(frame.copyOfRange(1, frame.size))
            FRAME_OPUS -> {
                if (frame.size <= AUDIO_HEADER_SIZE) return AvatarAudioFrame.Unknown
                val gen = readUint32BE(frame, 1)
                val ptsUs = readUint64BE(frame, 5)
                AvatarAudioFrame.Opus(
                    VoiceOpusPacket(
                        stamp = VoiceMediaStamp(gen = gen, ptsUs = ptsUs),
                        data = frame.copyOfRange(AUDIO_HEADER_SIZE, frame.size),
                    ),
                )
            }
            else -> AvatarAudioFrame.Unknown
        }
    }

    /** Parses one binary H.264 access unit frame on `/avatar/ws`; null for reserved or truncated frames. */
    fun parseVideoFrame(frame: ByteArray): VoiceAvatarAccessUnit? {
        if (frame.size <= VIDEO_HEADER_SIZE || frame[0] != FRAME_H264) return null
        val flags = frame[1].toInt() and 0xFF
        val gen = readUint32BE(frame, 2)
        val ptsUs = readUint64BE(frame, 6)
        return VoiceAvatarAccessUnit(
            stamp = VoiceMediaStamp(gen = gen, ptsUs = ptsUs),
            keyframe = (flags and VIDEO_KEYFRAME_FLAG) != 0,
            annexB = frame.copyOfRange(VIDEO_HEADER_SIZE, frame.size),
        )
    }

    /** Encodes a typed PCM frame (`0x01` + PCM16LE) for tests and wire round-trips. */
    fun encodePcmFrame(pcm: ByteArray): ByteArray = ByteArray(1 + pcm.size).apply {
        this[0] = FRAME_PCM
        pcm.copyInto(this, destinationOffset = 1)
    }

    /** Encodes an Opus frame (`0x02` + gen u32 + pts_us u64 + packet) for tests and wire round-trips. */
    fun encodeOpusFrame(packet: VoiceOpusPacket): ByteArray = ByteArray(AUDIO_HEADER_SIZE + packet.data.size).apply {
        this[0] = FRAME_OPUS
        writeUint32BE(this, 1, packet.stamp.gen)
        writeUint64BE(this, 5, packet.stamp.ptsUs)
        packet.data.copyInto(this, destinationOffset = AUDIO_HEADER_SIZE)
    }

    /** Encodes a video frame (`0x11` + flags + gen u32 + pts_us u64 + Annex-B) for tests and wire round-trips. */
    fun encodeVideoFrame(unit: VoiceAvatarAccessUnit): ByteArray = ByteArray(VIDEO_HEADER_SIZE + unit.annexB.size).apply {
        this[0] = FRAME_H264
        this[1] = if (unit.keyframe) VIDEO_KEYFRAME_FLAG.toByte() else 0
        writeUint32BE(this, 2, unit.stamp.gen)
        writeUint64BE(this, 6, unit.stamp.ptsUs)
        unit.annexB.copyInto(this, destinationOffset = VIDEO_HEADER_SIZE)
    }

    internal fun readUint32BE(data: ByteArray, offset: Int): Long =
        ((data[offset].toLong() and 0xFF) shl 24) or
            ((data[offset + 1].toLong() and 0xFF) shl 16) or
            ((data[offset + 2].toLong() and 0xFF) shl 8) or
            (data[offset + 3].toLong() and 0xFF)

    internal fun readUint64BE(data: ByteArray, offset: Int): Long {
        var value = 0L
        for (i in 0 until 8) {
            value = (value shl 8) or (data[offset + i].toLong() and 0xFF)
        }
        return value
    }

    private fun writeUint32BE(out: ByteArray, offset: Int, value: Long) {
        out[offset] = ((value ushr 24) and 0xFF).toByte()
        out[offset + 1] = ((value ushr 16) and 0xFF).toByte()
        out[offset + 2] = ((value ushr 8) and 0xFF).toByte()
        out[offset + 3] = (value and 0xFF).toByte()
    }

    private fun writeUint64BE(out: ByteArray, offset: Int, value: Long) {
        for (i in 0 until 8) {
            out[offset + i] = ((value ushr (56 - i * 8)) and 0xFF).toByte()
        }
    }
}

/** What the app offers in `start.avatar`: H.264 video and Opus audio. */
internal data class VoiceAvatarOffer(
    val video: List<String> = listOf(VoiceAvatarWire.VIDEO_H264),
    val audio: List<String> = listOf(VoiceAvatarWire.AUDIO_OPUS),
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("video", buildJsonArray { video.forEach { add(JsonPrimitive(it)) } })
        put("audio", buildJsonArray { audio.forEach { add(JsonPrimitive(it)) } })
    }
}

/** Avatar lifecycle state in `ready.avatar` and `avatar` frames. */
internal sealed interface VoiceAvatarState {
    data object Starting : VoiceAvatarState
    data object Live : VoiceAvatarState
    data object Off : VoiceAvatarState
    data class Other(val raw: String) : VoiceAvatarState

    companion object {
        fun parse(wire: String?): VoiceAvatarState = when (wire) {
            "starting" -> Starting
            "live" -> Live
            "off" -> Off
            else -> Other(wire.orEmpty())
        }
    }
}

/** Expected or decoded avatar video dimensions in pixels (`1..8192`). */
internal data class VoiceAvatarVideoSize(val width: Int, val height: Int) {
    val aspect: Float get() = if (width > 0 && height > 0) width.toFloat() / height.toFloat() else 1f

    companion object {
        private const val MIN_SIDE = 1
        private const val MAX_SIDE = 8192

        fun parse(obj: JsonObject?): VoiceAvatarVideoSize? {
            if (obj == null) return null
            val w = validSide((obj["width"] as? JsonPrimitive)?.doubleOrNull) ?: return null
            val h = validSide((obj["height"] as? JsonPrimitive)?.doubleOrNull) ?: return null
            return VoiceAvatarVideoSize(w, h)
        }

        private fun validSide(n: Double?): Int? {
            if (n == null || !n.isFinite() || n < MIN_SIDE || n > MAX_SIDE) return null
            val rounded = kotlin.math.round(n)
            if (rounded != n) return null
            return rounded.toInt()
        }
    }
}

/** `ready.avatar` payload on a call that negotiated `avatar`. */
internal data class VoiceAvatarReady(
    val state: VoiceAvatarState,
    val token: String,
    val reason: String? = null,
    val poster: String? = null,
    val video: VoiceAvatarVideoSize? = null,
) {
    companion object {
        fun parse(obj: JsonObject?): VoiceAvatarReady? {
            if (obj == null) return null
            val token = (obj["token"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotBlank() }
                ?: return null
            val state = VoiceAvatarState.parse((obj["state"] as? JsonPrimitive)?.takeIf { it.isString }?.content)
            val reason = (obj["reason"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotBlank() }
            val poster = VoiceAvatarWire.posterVersion((obj["poster"] as? JsonPrimitive)?.takeIf { it.isString }?.content)
            val video = VoiceAvatarVideoSize.parse(obj["video"] as? JsonObject)
            return VoiceAvatarReady(state = state, token = token, reason = reason, poster = poster, video = video)
        }
    }
}

/** Follow-up `{"type":"avatar", ...}` frame. */
internal data class VoiceAvatarStatus(
    val state: VoiceAvatarState,
    val reason: String? = null,
    val poster: String? = null,
    val video: VoiceAvatarVideoSize? = null,
) {
    companion object {
        fun parse(obj: JsonObject): VoiceAvatarStatus? {
            val rawState = (obj["state"] as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return null
            val reason = (obj["reason"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotBlank() }
            val poster = VoiceAvatarWire.posterVersion((obj["poster"] as? JsonPrimitive)?.takeIf { it.isString }?.content)
            val video = VoiceAvatarVideoSize.parse(obj["video"] as? JsonObject)
            return VoiceAvatarStatus(
                state = VoiceAvatarState.parse(rawState),
                reason = reason,
                poster = poster,
                video = video,
            )
        }
    }
}

/** Position on the avatar session's shared media timeline (`gen` and microsecond `pts_us`). */
internal data class VoiceMediaStamp(val gen: Long, val ptsUs: Long) {
    fun advancedByUs(deltaUs: Long): VoiceMediaStamp = copy(ptsUs = ptsUs + deltaUs)
}

/** One Opus packet from `/ws` (`0x02`). */
internal data class VoiceOpusPacket(val stamp: VoiceMediaStamp, val data: ByteArray) {
    override fun equals(other: Any?): Boolean =
        this === other || (other is VoiceOpusPacket && stamp == other.stamp && data.contentEquals(other.data))

    override fun hashCode(): Int = 31 * stamp.hashCode() + data.contentHashCode()
}

/** Decoded classification of a `/ws` binary frame when `avatar` is negotiated. */
internal sealed interface AvatarAudioFrame {
    data class Pcm(val bytes: ByteArray) : AvatarAudioFrame {
        override fun equals(other: Any?): Boolean =
            this === other || (other is Pcm && bytes.contentEquals(other.bytes))

        override fun hashCode(): Int = bytes.contentHashCode()
    }

    data class Opus(val packet: VoiceOpusPacket) : AvatarAudioFrame

    data object Unknown : AvatarAudioFrame
}

/** One H.264 Annex-B access unit from `/avatar/ws` (`0x11`). */
internal data class VoiceAvatarAccessUnit(
    val stamp: VoiceMediaStamp,
    val keyframe: Boolean,
    val annexB: ByteArray,
) {
    override fun equals(other: Any?): Boolean =
        this === other || (other is VoiceAvatarAccessUnit && stamp == other.stamp && keyframe == other.keyframe && annexB.contentEquals(other.annexB))

    override fun hashCode(): Int {
        var result = stamp.hashCode()
        result = 31 * result + keyframe.hashCode()
        result = 31 * result + annexB.contentHashCode()
        return result
    }
}

/** Parses `features` JSON array into a non-blank string set. */
internal fun parseFeatureSet(array: JsonArray?): Set<String> {
    if (array == null) return emptySet()
    return array.mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content?.takeIf(String::isNotBlank) }.toSet()
}

/** Minimal H.264 Annex-B NAL unit scanner for SPS/PPS extraction and IDR detection. */
internal object H264AnnexB {
    const val NAL_IDR = 5
    const val NAL_SPS = 7
    const val NAL_PPS = 8
    const val NAL_AUD = 9

    private val START_CODE_4 = byteArrayOf(0, 0, 0, 1)

    fun nalType(nal: ByteArray): Int = if (nal.isEmpty()) -1 else (nal[0].toInt() and 0x1F)

    /** Splits an Annex-B byte buffer into raw NAL unit payloads without 3- or 4-byte start codes. */
    fun splitNalUnits(annexB: ByteArray): List<ByteArray> {
        val starts = ArrayList<Pair<Int, Int>>()
        var i = 0
        while (i + 2 < annexB.size) {
            if (annexB[i] == 0.toByte() && annexB[i + 1] == 0.toByte() && annexB[i + 2] == 1.toByte()) {
                val codeStart = if (i > 0 && annexB[i - 1] == 0.toByte()) i - 1 else i
                starts.add(codeStart to (i + 3))
                i += 3
            } else {
                i++
            }
        }
        val out = ArrayList<ByteArray>(starts.size)
        for (idx in starts.indices) {
            val bodyStart = starts[idx].second
            val end = if (idx + 1 < starts.size) starts[idx + 1].first else annexB.size
            if (end > bodyStart) out.add(annexB.copyOfRange(bodyStart, end))
        }
        return out
    }

    /** Returns the last SPS and PPS NAL units (without start codes) when both are present. */
    fun parameterSets(units: List<ByteArray>): Pair<ByteArray, ByteArray>? {
        val sps = units.lastOrNull { nalType(it) == NAL_SPS } ?: return null
        val pps = units.lastOrNull { nalType(it) == NAL_PPS } ?: return null
        return sps to pps
    }

    /** Whether the access unit carries an IDR slice. */
    fun hasIdr(units: List<ByteArray>): Boolean = units.any { nalType(it) == NAL_IDR }

    /** Prepends a 4-byte Annex-B start code `00 00 00 01` to a raw NAL unit (for MediaCodec CSD-0 / CSD-1). */
    fun withStartCode(nal: ByteArray): ByteArray = ByteArray(4 + nal.size).apply {
        START_CODE_4.copyInto(this, 0)
        nal.copyInto(this, 4)
    }

    /** Reassembles Annex-B bytes stripping AUD (NAL type 9) units while preserving all others in order. */
    fun stripAud(units: List<ByteArray>): ByteArray {
        var total = 0
        for (u in units) {
            if (nalType(u) != NAL_AUD) total += 4 + u.size
        }
        val out = ByteArray(total)
        var pos = 0
        for (u in units) {
            if (nalType(u) == NAL_AUD) continue
            START_CODE_4.copyInto(out, pos)
            pos += 4
            u.copyInto(out, pos)
            pos += u.size
        }
        return out
    }
}
