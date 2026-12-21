package persona.module.knowledge.recording

import android.annotation.SuppressLint
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaFormat
import android.media.MediaMuxer
import android.media.MediaRecorder
import java.io.BufferedOutputStream
import java.io.File
import java.io.FileOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.sqrt

/**
 * Pure abstraction for segmented 16 kHz mono audio capture, allowing JVM tests to drive deterministic
 * segment rotation and level telemetry without hardware microphone access.
 */
internal interface AudioCaptureEngine {
    fun start(
        recordingId: String,
        outputDir: File,
        segmentDurationSeconds: () -> Int,
        onLevel: (Float) -> Unit,
        onSegmentFinalized: (LocalRecordingSegment) -> Unit,
        onError: (Throwable) -> Unit,
    ): Boolean

    fun stop(): LocalRecordingSegment?
}

/**
 * Bounded deadline & stall guard for [MediaCodec] output draining so a buggy codec that never emits
 * `BUFFER_FLAG_END_OF_STREAM` aborts cleanly instead of hanging indefinitely.
 */
internal class CodecDrainGuard(
    private val maxDurationNanos: Long = MAX_ENCODE_DURATION_NS,
    private val maxStallPolls: Int = MAX_STALL_POLLS,
    private val nanoTime: () -> Long = System::nanoTime,
) {
    private val startNs = nanoTime()
    private var consecutiveStalls = 0

    fun noteProgress() {
        consecutiveStalls = 0
    }

    fun noteNoProgress(): Boolean {
        consecutiveStalls += 1
        return !isExpired()
    }

    fun isExpired(): Boolean =
        consecutiveStalls >= maxStallPolls || (nanoTime() - startNs) >= maxDurationNanos

    companion object {
        const val MAX_ENCODE_DURATION_NS = 15_000_000_000L // 15 s upper bound per segment encode
        const val MAX_STALL_POLLS = 500
    }
}

/**
 * Android 16 kHz mono segmented recorder (`docs/apple/recording.md`):
 * - Captures 16 kHz mono PCM16 via [AudioRecord] so the microphone survives screen lock inside
 *   [MeetingRecordingService] (`FOREGROUND_SERVICE_MICROPHONE`).
 * - Rotates raw `.pcm` segments immediately inside the capture loop (<1 ms) and offloads 32 kbps AAC
 *   (`.m4a`) encoding onto a dedicated single-thread background executor so [AudioRecord] never drops
 *   frames waiting for [MediaCodec] / [MediaMuxer].
 * - Guards [MediaCodec] draining with [CodecDrainGuard] to prevent infinite loops on stalled codecs.
 */
internal class AndroidSegmentedAudioRecorder(
    private val aacEncoder: (pcmFile: File, targetM4a: File) -> Boolean = ::encodePcmToAacM4a,
) : AudioCaptureEngine {
    private val running = AtomicBoolean(false)
    private val captureThread = AtomicReference<Thread?>(null)
    private val encoderExecutor = AtomicReference<ExecutorService?>(null)
    private val lastFinalized = AtomicReference<LocalRecordingSegment?>(null)

    @SuppressLint("MissingPermission")
    override fun start(
        recordingId: String,
        outputDir: File,
        segmentDurationSeconds: () -> Int,
        onLevel: (Float) -> Unit,
        onSegmentFinalized: (LocalRecordingSegment) -> Unit,
        onError: (Throwable) -> Unit,
    ): Boolean {
        if (!running.compareAndSet(false, true)) return false
        lastFinalized.set(null)

        val minBuf = AudioRecord.getMinBufferSize(
            SAMPLE_RATE_HZ,
            AudioFormat.CHANNEL_IN_MONO,
            AudioFormat.ENCODING_PCM_16BIT,
        )
        if (minBuf <= 0) {
            running.set(false)
            return false
        }
        val bufferSize = maxOf(minBuf * 2, READ_CHUNK_BYTES * 4)
        val recorder = try {
            AudioRecord(
                MediaRecorder.AudioSource.VOICE_RECOGNITION,
                SAMPLE_RATE_HZ,
                AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT,
                bufferSize,
            )
        } catch (t: Throwable) {
            running.set(false)
            onError(t)
            return false
        }
        if (recorder.state != AudioRecord.STATE_INITIALIZED) {
            recorder.release()
            running.set(false)
            return false
        }

        val executor = Executors.newSingleThreadExecutor { r ->
            Thread(r, "persona-aac-encoder-$recordingId").apply { isDaemon = true }
        }
        encoderExecutor.set(executor)

        val thread = Thread({
            captureLoop(recorder, outputDir, executor, segmentDurationSeconds, onLevel, onSegmentFinalized, onError)
        }, "persona-meeting-recorder-$recordingId")
        captureThread.set(thread)
        thread.start()
        return true
    }

    override fun stop(): LocalRecordingSegment? {
        running.set(false)
        val thread = captureThread.getAndSet(null)
        if (thread != null && thread !== Thread.currentThread()) {
            try { thread.join(STOP_JOIN_TIMEOUT_MS) } catch (_: Throwable) {}
        }
        val executor = encoderExecutor.getAndSet(null)
        if (executor != null) {
            executor.shutdown()
            try {
                if (!executor.awaitTermination(ENCODER_DRAIN_TIMEOUT_MS, TimeUnit.MILLISECONDS)) {
                    executor.shutdownNow()
                }
            } catch (_: InterruptedException) {
                executor.shutdownNow()
                Thread.currentThread().interrupt()
            }
        }
        return lastFinalized.get()
    }

    private fun captureLoop(
        recorder: AudioRecord,
        outputDir: File,
        executor: ExecutorService,
        segmentDurationSeconds: () -> Int,
        onLevel: (Float) -> Unit,
        onSegmentFinalized: (LocalRecordingSegment) -> Unit,
        onError: (Throwable) -> Unit,
    ) {
        val readBuf = ByteArray(READ_CHUNK_BYTES)
        var segmentIndex = 0
        var totalSamples = 0L
        var writer: ActivePcmSegmentWriter? = null
        var smoothedLevel = 0f

        fun submitAsyncFinalize(raw: RawPcmSegment) {
            try {
                executor.execute {
                    val segment = finalizeSegmentOffCaptureThread(raw, aacEncoder)
                    lastFinalized.set(segment)
                    onSegmentFinalized(segment)
                }
            } catch (_: Throwable) {
                val fallback = raw.toPcmOnlySegment()
                lastFinalized.set(fallback)
                onSegmentFinalized(fallback)
            }
        }

        try {
            recorder.startRecording()
            while (running.get()) {
                val read = recorder.read(readBuf, 0, readBuf.size)
                if (read <= 0) {
                    if (read < 0) break
                    continue
                }
                val evenBytes = read - (read % 2)
                if (evenBytes <= 0) continue

                if (writer == null) {
                    val startSec = totalSamples.toDouble() / SAMPLE_RATE_HZ.toDouble()
                    writer = ActivePcmSegmentWriter(outputDir, segmentIndex, startSec)
                }
                writer.writePcm(readBuf, evenBytes)
                totalSamples += (evenBytes / 2).toLong()

                val rms = computeRmsLevel(readBuf, evenBytes)
                smoothedLevel = smoothedLevel * 0.72f + rms * 0.28f
                onLevel(smoothedLevel)

                val limitSamples = segmentDurationSeconds().coerceIn(MIN_SEGMENT_SECONDS, MAX_SEGMENT_SECONDS).toLong() * SAMPLE_RATE_HZ
                if (writer.samplesWritten >= limitSamples) {
                    val closed = writer.closePcm()
                    writer = null
                    segmentIndex += 1
                    if (closed != null) {
                        submitAsyncFinalize(closed)
                    }
                }
            }
        } catch (t: Throwable) {
            onError(t)
        } finally {
            try { recorder.stop() } catch (_: Throwable) {}
            try { recorder.release() } catch (_: Throwable) {}
            val tail = writer?.closePcm()
            if (tail != null) {
                submitAsyncFinalize(tail)
            }
            onLevel(0f)
            running.set(false)
        }
    }

    companion object {
        const val SAMPLE_RATE_HZ = 16_000
        const val AAC_BIT_RATE = 32_000
        const val FOREGROUND_SEGMENT_SECONDS = 30
        const val BACKGROUND_SEGMENT_SECONDS = 60
        private const val MIN_SEGMENT_SECONDS = 5
        private const val MAX_SEGMENT_SECONDS = 120
        private const val READ_CHUNK_BYTES = 3_200 // 100 ms of 16 kHz mono PCM16
        private const val STOP_JOIN_TIMEOUT_MS = 3_000L
        private const val ENCODER_DRAIN_TIMEOUT_MS = 6_000L
        private const val CODEC_TIMEOUT_US = 10_000L

        internal fun computeRmsLevel(pcmBytes: ByteArray, length: Int): Float {
            val samples = length / 2
            if (samples <= 0) return 0f
            val bb = ByteBuffer.wrap(pcmBytes, 0, samples * 2).order(ByteOrder.LITTLE_ENDIAN)
            var sumSq = 0.0
            for (i in 0 until samples) {
                val s = bb.short.toDouble() / 32768.0
                sumSq += s * s
            }
            val rms = sqrt(sumSq / samples.toDouble())
            return (rms * 3.2).toFloat().coerceIn(0f, 1f)
        }

        internal fun finalizeSegmentOffCaptureThread(
            raw: RawPcmSegment,
            encoder: (File, File) -> Boolean,
        ): LocalRecordingSegment {
            val aacTmp = File(raw.outputDir, "${raw.baseName}.m4a.tmp")
            val aacFinal = File(raw.outputDir, "${raw.baseName}.m4a")
            val encoded = try {
                encoder(raw.pcmFile, aacTmp)
            } catch (_: Throwable) {
                false
            }
            if (encoded && aacTmp.exists() && aacTmp.length() > 0L) {
                if (!aacTmp.renameTo(aacFinal)) {
                    aacTmp.copyTo(aacFinal, overwrite = true)
                    aacTmp.delete()
                }
            } else {
                aacTmp.delete()
            }
            val durationSeconds = raw.samplesWritten.toDouble() / SAMPLE_RATE_HZ.toDouble()
            val hasAac = aacFinal.exists() && aacFinal.length() > 0L
            return LocalRecordingSegment(
                index = raw.index,
                startSeconds = raw.startSeconds,
                durationSeconds = durationSeconds,
                aacFileName = if (hasAac) aacFinal.name else raw.pcmFile.name,
                pcmFileName = raw.pcmFile.name,
                finalized = true,
                audioUploaded = false,
                sizeBytes = if (hasAac) aacFinal.length() else raw.pcmFile.length(),
            )
        }

        internal fun encodePcmToAacM4a(pcmFile: File, targetM4a: File): Boolean {
            var codec: MediaCodec? = null
            var muxer: MediaMuxer? = null
            var muxerStarted = false
            val guard = CodecDrainGuard()
            return try {
                val format = MediaFormat.createAudioFormat(
                    MediaFormat.MIMETYPE_AUDIO_AAC,
                    SAMPLE_RATE_HZ,
                    1,
                ).apply {
                    setInteger(MediaFormat.KEY_AAC_PROFILE, MediaCodecInfo.CodecProfileLevel.AACObjectLC)
                    setInteger(MediaFormat.KEY_BIT_RATE, AAC_BIT_RATE)
                    setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, 16_384)
                }
                codec = MediaCodec.createEncoderByType(MediaFormat.MIMETYPE_AUDIO_AAC)
                codec.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE)
                codec.start()

                muxer = MediaMuxer(targetM4a.absolutePath, MediaMuxer.OutputFormat.MUXER_OUTPUT_MPEG_4)
                var trackIndex = -1
                val bufferInfo = MediaCodec.BufferInfo()
                var inputDone = false
                var outputDone = false
                var ptsSamples = 0L
                val chunk = ByteArray(4_096)

                pcmFile.inputStream().use { input ->
                    while (!outputDone && !guard.isExpired()) {
                        var madeProgress = false
                        if (!inputDone) {
                            val inIdx = codec.dequeueInputBuffer(CODEC_TIMEOUT_US)
                            if (inIdx >= 0) {
                                madeProgress = true
                                val inBuf = codec.getInputBuffer(inIdx)!!
                                inBuf.clear()
                                val read = input.read(chunk, 0, minOf(chunk.size, inBuf.capacity()))
                                if (read <= 0) {
                                    codec.queueInputBuffer(inIdx, 0, 0, ptsUs(ptsSamples), MediaCodec.BUFFER_FLAG_END_OF_STREAM)
                                    inputDone = true
                                } else {
                                    inBuf.put(chunk, 0, read)
                                    codec.queueInputBuffer(inIdx, 0, read, ptsUs(ptsSamples), 0)
                                    ptsSamples += (read / 2).toLong()
                                }
                            }
                        }
                        val outIdx = codec.dequeueOutputBuffer(bufferInfo, CODEC_TIMEOUT_US)
                        when {
                            outIdx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                                madeProgress = true
                                trackIndex = muxer.addTrack(codec.outputFormat)
                                muxer.start()
                                muxerStarted = true
                            }
                            outIdx >= 0 -> {
                                madeProgress = true
                                val outBuf = codec.getOutputBuffer(outIdx)
                                val isConfig = (bufferInfo.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0
                                if (!isConfig && bufferInfo.size > 0 && muxerStarted && outBuf != null) {
                                    outBuf.position(bufferInfo.offset)
                                    outBuf.limit(bufferInfo.offset + bufferInfo.size)
                                    muxer.writeSampleData(trackIndex, outBuf, bufferInfo)
                                }
                                codec.releaseOutputBuffer(outIdx, false)
                                if ((bufferInfo.flags and MediaCodec.BUFFER_FLAG_END_OF_STREAM) != 0) {
                                    outputDone = true
                                }
                            }
                        }
                        if (madeProgress) guard.noteProgress() else guard.noteNoProgress()
                    }
                }
                muxerStarted && outputDone
            } catch (_: Throwable) {
                false
            } finally {
                try { codec?.stop() } catch (_: Throwable) {}
                try { codec?.release() } catch (_: Throwable) {}
                if (muxerStarted) try { muxer?.stop() } catch (_: Throwable) {}
                try { muxer?.release() } catch (_: Throwable) {}
            }
        }

        private fun ptsUs(samples: Long): Long = (samples * 1_000_000L) / SAMPLE_RATE_HZ.toLong()
    }
}

internal data class RawPcmSegment(
    val outputDir: File,
    val index: Int,
    val baseName: String,
    val startSeconds: Double,
    val samplesWritten: Long,
    val pcmFile: File,
) {
    fun toPcmOnlySegment(): LocalRecordingSegment = LocalRecordingSegment(
        index = index,
        startSeconds = startSeconds,
        durationSeconds = samplesWritten.toDouble() / AndroidSegmentedAudioRecorder.SAMPLE_RATE_HZ.toDouble(),
        aacFileName = pcmFile.name,
        pcmFileName = pcmFile.name,
        finalized = true,
        audioUploaded = false,
        sizeBytes = pcmFile.length(),
    )
}

/**
 * Lightweight PCM-only segment writer invoked on the [AudioRecord] capture thread.
 * Closing only flushes and atomically renames `.pcm.tmp` -> `.pcm` without blocking on [MediaCodec].
 */
private class ActivePcmSegmentWriter(
    private val outputDir: File,
    private val index: Int,
    private val startSeconds: Double,
) {
    private val baseName = String.format(Locale.US, "seg-%04d", index)
    private val pcmTmp = File(outputDir, "$baseName.pcm.tmp")
    private val pcmFinal = File(outputDir, "$baseName.pcm")
    private val pcmOut = BufferedOutputStream(FileOutputStream(pcmTmp))
    var samplesWritten: Long = 0L
        private set

    fun writePcm(data: ByteArray, length: Int) {
        pcmOut.write(data, 0, length)
        samplesWritten += (length / 2).toLong()
    }

    fun closePcm(): RawPcmSegment? {
        try { pcmOut.flush() } catch (_: Throwable) {}
        try { pcmOut.close() } catch (_: Throwable) {}
        if (samplesWritten <= 0L) {
            pcmTmp.delete()
            return null
        }
        if (!pcmTmp.renameTo(pcmFinal)) {
            pcmTmp.copyTo(pcmFinal, overwrite = true)
            pcmTmp.delete()
        }
        return RawPcmSegment(
            outputDir = outputDir,
            index = index,
            baseName = baseName,
            startSeconds = startSeconds,
            samplesWritten = samplesWritten,
            pcmFile = pcmFinal,
        )
    }
}
