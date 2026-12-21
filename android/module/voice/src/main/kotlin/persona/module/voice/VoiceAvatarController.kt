package persona.module.voice

import android.os.SystemClock
import android.view.Surface
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Immutable UI snapshot of the voice avatar's state (docs/assistant/voice.md §5.13).
 * Exposed inside [VoiceState] so Compose renders purely from state without reading mutable controller fields.
 */
internal data class VoiceAvatarSnapshot(
    val negotiated: Boolean = false,
    val state: VoiceAvatarState = VoiceAvatarState.Off,
    val showingVideo: Boolean = false,
    val mode: VoiceAvatarMode = VoiceAvatarMode.Full,
    val poster: VoiceAvatarPosterState = VoiceAvatarPosterState.None,
    val announcedSize: VoiceAvatarVideoSize? = null,
    val decodedSize: VoiceAvatarVideoSize? = null,
    val deviceVideoAllowed: Boolean = true,
    val pageVisible: Boolean = true,
    val voiceAsPcm: Boolean = false,
) {
    /** Box aspect ratio (width / height): decoded frame once available, else announced size, else square. */
    val aspect: Float get() = VoiceAvatarLayout.aspect(decodedSize, announcedSize)

    /** Whether live video is currently wanted by the client (`avatar_view: true`). */
    val videoWanted: Boolean
        get() = negotiated && state != VoiceAvatarState.Off && mode.showsVideo && deviceVideoAllowed && pageVisible

    /** Whether the stage shows video right now (live, wanted, frame actually rendered to a valid Surface within 1 s, not PCM fallback). */
    val videoVisible: Boolean
        get() = videoWanted && state == VoiceAvatarState.Live && showingVideo && !voiceAsPcm

    /** Backdrop ARGB sampled from the poster edge when available. */
    val backdropArgb: Int? get() = poster.imageOrNull?.backdropArgb
}

/**
 * Coordinates the voice avatar lifecycle for one [VoiceSession] (docs/assistant/voice.md §5.13):
 * - Negotiation via `ready.features` ("avatar") and `ready.avatar` (`state`, `token`, `poster`, `video`).
 * - Follow-up `avatar` frames (`starting` / `live` / `off`, updated `poster` or `video`).
 * - Immediate `{"type":"avatar_view","on":true|false}` after `ready` and on every visibility / background /
 *   mode / battery-saver / reduced-motion change.
 * - Dedicated `/avatar/ws?call=<token>` socket (a newer socket replaces an older one, retry backoff 1s/2s/4s).
 * - H.264 decoding via [VoiceAvatarVideoDecoder] (always decoding every access unit even while hidden).
 * - True audio-clock scheduling of decoded output buffers ([VoiceAvatarSchedule]<[DecodedVideoBuffer]>):
 *   early frames wait in the schedule until the audio playhead reaches their `pts_us`, late frames (> 100 ms)
 *   are discarded, `clear(gen=N)` discards queued buffers of cut generations immediately, and `showingVideo`
 *   never turns true unless a buffer is actually rendered onto a valid Surface.
 * - Stall fallback (> 1 s without a decoded frame) and PCM fallback (falls back to poster, else VoiceOrb).
 */
internal class VoiceAvatarController(
    private val scope: CoroutineScope,
    private val initialMode: VoiceAvatarMode,
    private val initialDeviceVideoAllowed: Boolean = true,
    private val initialPageVisible: Boolean = true,
    private val sendControl: (String) -> Unit,
    private val openVideoSocket: (callToken: String, listener: VoiceSocketListener) -> VoiceSocket,
    private val playhead: () -> VoiceMediaStamp?,
    private val posterLoader: VoiceAvatarPosterLoader,
    private val decoderFactory: (VoiceAvatarDecoderCallbacks, VoiceAvatarVideoSize?) -> VoiceAvatarVideoDecoder =
        { cb, size -> AndroidH264AvatarDecoder(cb, size) },
    private val nowMs: () -> Long = { SystemClock.elapsedRealtime() },
    maxBufferedFrames: Int = DEFAULT_MAX_BUFFERED_FRAMES,
    private val onSnapshot: (VoiceAvatarSnapshot) -> Unit,
) {
    private val lock = Any()
    private val schedule = VoiceAvatarSchedule<DecodedVideoBuffer>(
        maxPictures = maxBufferedFrames,
        onDiscard = { it.discard() },
    )

    private var connected = false
    private var negotiated = false
    private var state: VoiceAvatarState = VoiceAvatarState.Off
    private var mode: VoiceAvatarMode = initialMode
    private var deviceVideoAllowed: Boolean = initialDeviceVideoAllowed
    private var pageVisible: Boolean = initialPageVisible
    private var showingVideo = false
    private var announcedSize: VoiceAvatarVideoSize? = null
    private var decodedSize: VoiceAvatarVideoSize? = null
    private var token: String? = null
    private var tokenGone = false
    private var viewSent: Boolean? = null

    private var videoSocket: VoiceSocket? = null
    private var socketEpoch = 0
    private var decoder: VoiceAvatarVideoDecoder? = null
    private var surface: Surface? = null
    private var attempt = 0
    private var retryJob: Job? = null
    private var stallJob: Job? = null
    private var tickJob: Job? = null

    private var lastDecodedAtMs: Long? = null
    private var voiceAsPcm = false
    private var pcmReplyEnded = false
    private var pcmArrivedAtMs = 0L
    private var audioPlaying = false
    private var stopped = false

    /** Current clear generation watermark (`gen != 0 && gen <= cut` is dropped/hidden). */
    val cut: Long get() = synchronized(lock) { schedule.cut }

    /** Number of decoded video buffers currently waiting in the audio-clock schedule. */
    val pendingBuffers: Int get() = synchronized(lock) { schedule.pendingCount }

    /** Whether an Opus frame with [gen] must be dropped because of a prior `clear(gen)`. */
    fun shouldDropOpus(gen: Long): Boolean = synchronized(lock) {
        negotiated && schedule.isCut(gen)
    }

    /** Current UI snapshot. */
    fun snapshot(): VoiceAvatarSnapshot = synchronized(lock) { buildSnapshotLocked() }

    /** Called on `ready`: negotiates avatar features, starts poster fetch, and sends initial `avatar_view`. */
    fun onReady(ready: VoiceEvent.Ready) {
        var posterVersionToWant: String? = null
        var wantPosterCall = false
        val toSend: String?
        val snap: VoiceAvatarSnapshot
        synchronized(lock) {
            if (stopped) return
            connected = true
            viewSent = null
            schedule.resetAll()
            voiceAsPcm = false
            pcmReplyEnded = false
            tokenGone = false
            decodedSize = null
            showingVideo = false
            lastDecodedAtMs = null

            val av = ready.avatar
            val has = VoiceAvatarWire.FEATURE in ready.features && av != null
            negotiated = has
            if (av != null && VoiceAvatarWire.FEATURE in ready.features) {
                token = av.token
                state = av.state
                announcedSize = av.video
                posterVersionToWant = av.poster
                wantPosterCall = true
            } else {
                token = null
                state = VoiceAvatarState.Off
                announcedSize = null
            }
            toSend = syncViewAndSocketLocked()
            snap = buildSnapshotLocked()
        }
        toSend?.let(sendControl)
        if (wantPosterCall) posterLoader.want(posterVersionToWant) else posterLoader.end()
        onSnapshot(snap)
    }

    /** Called on follow-up `{"type":"avatar", ...}` frames. */
    fun onAvatarStatus(status: VoiceAvatarStatus) {
        val posterVersion = status.poster
        val toSend: String?
        val snap: VoiceAvatarSnapshot
        val active: Boolean
        synchronized(lock) {
            if (stopped || !negotiated) return
            active = true
            if (status.state == VoiceAvatarState.Starting && state != VoiceAvatarState.Starting) {
                schedule.reset()
                lastDecodedAtMs = null
                showingVideo = false
            }
            state = status.state
            if (status.video != null) announcedSize = status.video
            if (status.state != VoiceAvatarState.Live) showingVideo = false
            toSend = syncViewAndSocketLocked()
            snap = buildSnapshotLocked()
        }
        if (active) {
            posterLoader.want(posterVersion)
            toSend?.let(sendControl)
            onSnapshot(snap)
        }
    }

    /** Called when poster loader updates its state. */
    fun onPosterStateChanged() {
        val snap = synchronized(lock) {
            if (stopped) return
            buildSnapshotLocked()
        }
        onSnapshot(snap)
    }

    /** Called when an Opus packet arrives (before/at playout) to hold the idle clock until audio starts. */
    fun onOpusAudioArrived(stamp: VoiceMediaStamp) {
        synchronized(lock) {
            if (stopped || !negotiated) return
            if (voiceAsPcm) pcmReplyEnded = true
            schedule.voiceArrived(stamp, nowMs())
        }
    }

    /** Called when a PCM (`0x01`) reply arrives on an avatar-negotiated call: falls back to poster/orb. */
    fun onPcmAudioArrived() {
        val snap = synchronized(lock) {
            if (stopped || !negotiated) return
            voiceAsPcm = true
            pcmReplyEnded = false
            pcmArrivedAtMs = nowMs()
            val changed = showingVideo
            showingVideo = false
            if (changed) buildSnapshotLocked() else null
        }
        snap?.let(onSnapshot)
    }

    /** Called on `{"type":"reply","state":"end"}`. */
    fun onReplyEnded() {
        val snap = synchronized(lock) {
            if (stopped || !voiceAsPcm) return
            if (audioPlaying) {
                pcmReplyEnded = true
                null
            } else {
                voiceAsPcm = false
                pcmReplyEnded = false
                buildSnapshotLocked()
            }
        }
        snap?.let(onSnapshot)
    }

    /** Called when [VoiceAudio.Listener.onSpeaking] toggles. */
    fun onAudioPlaying(playing: Boolean) {
        val snap = synchronized(lock) {
            audioPlaying = playing
            if (!playing && voiceAsPcm && pcmReplyEnded) {
                voiceAsPcm = false
                pcmReplyEnded = false
                buildSnapshotLocked()
            } else {
                null
            }
        }
        snap?.let(onSnapshot)
    }

    /**
     * Called on `clear(gen=N)` or local `interrupt()`: raises clear watermark, immediately discards all
     * buffered output frames belonging to `gen != 0 && gen <= cut`, and hides video (showing poster /
     * fallback) until fresh un-cut or idle frames are rendered.
     */
    fun onClear(gen: Long?) {
        val snap = synchronized(lock) {
            if (stopped || !negotiated) return
            voiceAsPcm = false
            pcmReplyEnded = false
            schedule.clear(gen)
            showingVideo = false
            buildSnapshotLocked()
        }
        onSnapshot(snap)
    }

    /** Updates the user's presentation mode (`Full` / `Side` / `Voice`). */
    fun setMode(next: VoiceAvatarMode) {
        val toSend: String?
        val snap: VoiceAvatarSnapshot
        synchronized(lock) {
            if (stopped || mode == next) return
            mode = next
            if (!next.showsVideo) showingVideo = false
            toSend = syncViewAndSocketLocked()
            snap = buildSnapshotLocked()
        }
        toSend?.let(sendControl)
        onSnapshot(snap)
    }

    /**
     * Updates visibility and device capability flags (page shown/left, app foreground/background,
     * battery saver, animations disabled). Sends `avatar_view` whenever wanted state changes.
     */
    fun setVisibility(pageVisible: Boolean = this.pageVisible, deviceVideoAllowed: Boolean = this.deviceVideoAllowed) {
        val toSend: String?
        val snap: VoiceAvatarSnapshot
        synchronized(lock) {
            if (stopped || (this.pageVisible == pageVisible && this.deviceVideoAllowed == deviceVideoAllowed)) return
            this.pageVisible = pageVisible
            this.deviceVideoAllowed = deviceVideoAllowed
            if (!pageVisible || !deviceVideoAllowed) showingVideo = false
            toSend = syncViewAndSocketLocked()
            snap = buildSnapshotLocked()
        }
        toSend?.let(sendControl)
        onSnapshot(snap)
    }

    /** Attaches or detaches the [TextureView] rendering [Surface]. */
    fun attachSurface(surface: Surface?) {
        val (dec, snap) = synchronized(lock) {
            this.surface = surface
            val detached = surface == null || !surface.isValid
            val changed = detached && showingVideo
            if (detached) showingVideo = false
            decoder to (if (changed) buildSnapshotLocked() else null)
        }
        dec?.attachSurface(surface)
        snap?.let(onSnapshot)
    }

    /**
     * Advances the display schedule once against the current audio playhead and clock (also callable
     * directly from unit tests for deterministic frame-sync assertions).
     */
    fun tick() {
        val now = nowMs()
        val voice = playhead()
        val snap = synchronized(lock) {
            if (stopped || !wantedLocked()) return
            drainScheduleLocked(voice, now)
        }
        snap?.let(onSnapshot)
    }

    /** Ends the avatar controller when the call stops or disconnects. */
    fun stop() {
        val toSend: String?
        synchronized(lock) {
            if (stopped) return
            stopped = true
            toSend = if (connected && negotiated && viewSent == true) {
                viewSent = false
                avatarViewFrame(false)
            } else {
                null
            }
            connected = false
            closeVideoSocketLocked()
            schedule.resetAll()
            showingVideo = false
        }
        toSend?.let(sendControl)
        posterLoader.end()
    }

    /** Evaluates whether video is currently wanted; sends `avatar_view` on change and opens/closes `/avatar/ws`. */
    private fun syncViewAndSocketLocked(): String? {
        val want = wantedLocked()
        val controlFrame = if (connected && negotiated && viewSent != want) {
            viewSent = want
            avatarViewFrame(want)
        } else {
            null
        }
        if (want) {
            if (videoSocket == null && retryJob == null && !tokenGone) {
                openVideoSocketLocked()
            }
        } else {
            closeVideoSocketLocked()
            showingVideo = false
        }
        return controlFrame
    }

    private fun wantedLocked(): Boolean =
        negotiated && connected && state != VoiceAvatarState.Off && mode.showsVideo && deviceVideoAllowed && pageVisible

    private fun openVideoSocketLocked() {
        val callToken = token ?: return
        val epoch = ++socketEpoch
        schedule.reset()
        lastDecodedAtMs = null
        showingVideo = false

        val dec = decoderFactory(
            object : VoiceAvatarDecoderCallbacks {
                override fun onDecodedBuffer(
                    stamp: VoiceMediaStamp,
                    size: VoiceAvatarVideoSize?,
                    buffer: DecodedVideoBuffer,
                ) = handleDecodedBuffer(epoch, stamp, size, buffer)

                override fun onVideoSize(size: VoiceAvatarVideoSize) = handleVideoSize(epoch, size)
            },
            decodedSize ?: announcedSize,
        )
        surface?.let { dec.attachSurface(it) }
        decoder = dec

        val listener = object : VoiceSocketListener {
            override fun onOpen() {
                synchronized(lock) {
                    if (epoch != socketEpoch || stopped) return
                    attempt = 0
                }
            }

            override fun onText(text: String) = Unit

            override fun onBinary(bytes: ByteArray) {
                val unit = VoiceAvatarWire.parseVideoFrame(bytes) ?: return
                val targetDecoder = synchronized(lock) {
                    if (epoch != socketEpoch || stopped) null else decoder
                }
                // Always decode every H.264 access unit even if its generation is cut/hidden so reference frames stay intact.
                targetDecoder?.decode(unit)
            }

            override fun onClosed(code: Int, reason: String) {
                handleVideoSocketClosed(epoch, status = null, replaced = code == 1000 && reason == "replaced")
            }

            override fun onFailure(error: Throwable, status: Int?) {
                handleVideoSocketClosed(epoch, status = status, replaced = false)
            }
        }

        val sock = try {
            openVideoSocket(callToken, listener)
        } catch (_: Exception) {
            dec.close()
            decoder = null
            scheduleRetryLocked()
            return
        }
        videoSocket = sock
    }

    private fun handleVideoSocketClosed(epoch: Int, status: Int?, replaced: Boolean) {
        val snap = synchronized(lock) {
            if (epoch != socketEpoch || stopped) return
            videoSocket = null
            schedule.reset()
            decoder?.close()
            decoder = null
            stallJob?.cancel()
            stallJob = null
            tickJob?.cancel()
            tickJob = null
            showingVideo = false
            if (status == 404) {
                tokenGone = true
            } else if (!replaced && wantedLocked()) {
                scheduleRetryLocked()
            }
            buildSnapshotLocked()
        }
        onSnapshot(snap)
    }

    private fun handleDecodedBuffer(
        epoch: Int,
        stamp: VoiceMediaStamp,
        size: VoiceAvatarVideoSize?,
        buffer: DecodedVideoBuffer,
    ) {
        val now = nowMs()
        val voice = playhead()
        val snap = synchronized(lock) {
            if (epoch != socketEpoch || stopped || !wantedLocked()) {
                buffer.discard()
                return@synchronized null
            }
            lastDecodedAtMs = now
            attempt = 0
            var changed = false
            if (size != null && size != decodedSize) {
                decodedSize = size
                changed = true
            }
            val avatarHeard = voice != null && !schedule.isCut(voice.gen)
            if (voiceAsPcm && ((pcmReplyEnded && avatarHeard) || (!audioPlaying && now - pcmArrivedAtMs > PCM_QUIET_MS))) {
                voiceAsPcm = false
                pcmReplyEnded = false
                changed = true
            }
            if (state != VoiceAvatarState.Live || voiceAsPcm || schedule.isCut(stamp.gen)) {
                buffer.discard()
                if (showingVideo) {
                    showingVideo = false
                    changed = true
                }
                return@synchronized if (changed) buildSnapshotLocked() else null
            }
            if (!buffer.hasSurface) {
                // Never flip showingVideo = true without a valid Surface (would fade out poster onto black).
                buffer.discard()
                if (showingVideo) {
                    showingVideo = false
                    changed = true
                }
                return@synchronized if (changed) buildSnapshotLocked() else null
            }
            schedule.add(stamp, buffer)
            val drainedSnap = drainScheduleLocked(voice, now)
            if (schedule.pendingCount > 0) ensureTickLoopLocked()
            drainedSnap ?: if (changed) buildSnapshotLocked() else null
        }
        snap?.let(onSnapshot)
    }

    /** Runs one schedule step under [lock], rendering a due buffer onto its Surface when valid. */
    private fun drainScheduleLocked(voice: VoiceMediaStamp?, now: Long): VoiceAvatarSnapshot? {
        if (state != VoiceAvatarState.Live || voiceAsPcm) {
            if (showingVideo) {
                showingVideo = false
                return buildSnapshotLocked()
            }
            return null
        }
        val decision = schedule.next(voice, now)
        val entry = decision.show
        var changed = false
        if (entry != null) {
            val buffer = entry.picture
            val rendered = if (buffer.hasSurface) buffer.render() else {
                buffer.discard()
                false
            }
            if (rendered) {
                if (!showingVideo) {
                    showingVideo = true
                    changed = true
                }
                armStallWatchLocked()
            } else if (showingVideo) {
                showingVideo = false
                changed = true
            }
        }
        val last = lastDecodedAtMs
        if (showingVideo && (last == null || now - last > STALL_AFTER_MS)) {
            showingVideo = false
            changed = true
        }
        return if (changed) buildSnapshotLocked() else null
    }

    private fun ensureTickLoopLocked() {
        if (tickJob?.isActive == true) return
        tickJob = scope.launch {
            while (true) {
                delay(TICK_INTERVAL_MS)
                val now = nowMs()
                val voice = playhead()
                val snap = synchronized(lock) {
                    if (stopped || !wantedLocked() || schedule.pendingCount == 0) {
                        tickJob = null
                        return@launch
                    }
                    drainScheduleLocked(voice, now)
                }
                snap?.let(onSnapshot)
            }
        }
    }

    private fun handleVideoSize(epoch: Int, size: VoiceAvatarVideoSize) {
        val snap = synchronized(lock) {
            if (epoch != socketEpoch || stopped || decodedSize == size) return
            decodedSize = size
            buildSnapshotLocked()
        }
        onSnapshot(snap)
    }

    private fun armStallWatchLocked() {
        stallJob?.cancel()
        stallJob = scope.launch {
            delay(STALL_AFTER_MS + STALL_CHECK_MARGIN_MS)
            val snap = synchronized(lock) {
                if (stopped || !showingVideo) return@synchronized null
                val last = lastDecodedAtMs
                if (last == null || nowMs() - last > STALL_AFTER_MS) {
                    showingVideo = false
                    buildSnapshotLocked()
                } else {
                    null
                }
            }
            snap?.let(onSnapshot)
        }
    }

    private fun scheduleRetryLocked() {
        if (retryJob != null || !wantedLocked()) return
        val delayMs = RETRY_DELAYS_MS[attempt.coerceAtMost(RETRY_DELAYS_MS.lastIndex)]
        attempt++
        retryJob = scope.launch {
            delay(delayMs)
            synchronized(lock) {
                retryJob = null
                if (!stopped && wantedLocked() && videoSocket == null && !tokenGone) {
                    openVideoSocketLocked()
                }
            }
        }
    }

    private fun closeVideoSocketLocked() {
        retryJob?.cancel()
        retryJob = null
        stallJob?.cancel()
        stallJob = null
        tickJob?.cancel()
        tickJob = null
        attempt = 0
        socketEpoch++
        val sock = videoSocket
        videoSocket = null
        val dec = decoder
        decoder = null
        schedule.reset()
        lastDecodedAtMs = null
        sock?.close(1000, "bye")
        dec?.close()
    }

    private fun buildSnapshotLocked(): VoiceAvatarSnapshot = VoiceAvatarSnapshot(
        negotiated = negotiated,
        state = state,
        showingVideo = showingVideo,
        mode = mode,
        poster = posterLoader.current(),
        announcedSize = announcedSize,
        decodedSize = decodedSize,
        deviceVideoAllowed = deviceVideoAllowed,
        pageVisible = pageVisible,
        voiceAsPcm = voiceAsPcm,
    )

    companion object {
        const val STALL_AFTER_MS = 1_000L
        private const val STALL_CHECK_MARGIN_MS = 40L
        const val PCM_QUIET_MS = 3_000L
        const val TICK_INTERVAL_MS = 16L
        const val DEFAULT_MAX_BUFFERED_FRAMES = 4
        val RETRY_DELAYS_MS = longArrayOf(1_000L, 2_000L, 4_000L)
    }
}
