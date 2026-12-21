package persona.module.voice

import android.os.SystemClock
import android.view.Surface
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * One voice conversation with the hub's voice extension (docs/extensions/extensions.md "Voice", docs/assistant/voice.md
 * §3 & §5.13). Full duplex: once the extension is ready the microphone goes up all the time, silence and muted frames too
 * (the model decides when a turn ends), the extension's voice comes down and plays at once (raw PCM on protocol 1 or
 * non-avatar calls, typed `0x01` PCM / `0x02` Opus when `avatar` is negotiated), and a `clear` drops what has not been
 * played (plus any cut reply generation on avatar calls). [start] once, [stop] when the page goes away; everything after
 * [stop] is ignored.
 *
 * The socket and the audio call in on their own threads; the state is safe to read from any.
 */
internal class VoiceSession(
    private val extensions: VoiceExtensions,
    private val extensionId: String,
    private val voice: String?,
    private val model: String?,
    private val audio: VoiceAudio,
    private val text: VoiceText,
    private val manager: String? = null,
    private val protocol: Int = 1,
    private val target: VoiceTarget? = null,
    private val avatarOffer: VoiceAvatarOffer? = null,
    initialAvatarMode: VoiceAvatarMode = VoiceAvatarMode.Full,
    initialPageVisible: Boolean = true,
    initialDeviceVideoAllowed: Boolean = true,
    posterCacheKey: String = "",
    externalScope: CoroutineScope? = null,
    private val opusDecoderFactory: (outputRate: Int) -> OpusAudioDecoder = { AndroidOpusDecoder(it) },
    videoDecoderFactory: (VoiceAvatarDecoderCallbacks, VoiceAvatarVideoSize?) -> VoiceAvatarVideoDecoder =
        { cb, size -> AndroidH264AvatarDecoder(cb, size) },
    decodePoster: suspend (ByteArray, String, String?) -> VoiceAvatarPosterImage? = { bytes, version, etag ->
        withContext(Dispatchers.Default) { decodeAvatarPosterBytes(bytes, version, etag) }
    },
    nowMs: () -> Long = { SystemClock.elapsedRealtime() },
) {
    private val ownedScope: CoroutineScope? = if (externalScope == null) CoroutineScope(SupervisorJob() + Dispatchers.Default) else null
    private val scope: CoroutineScope = externalScope ?: ownedScope!!

    private val mutable = MutableStateFlow(VoiceState())
    val state: StateFlow<VoiceState> = mutable.asStateFlow()
    private val heard = MutableStateFlow(0f)

    /** The microphone's loudness 0…1, smoothed; apart from [state] because it changes 50 times a second. */
    val level: StateFlow<Float> = heard.asStateFlow()

    private val lock = Any()
    @Volatile private var socket: VoiceSocket? = null
    private var opened = false
    private var started = false
    private var audible = false
    @Volatile private var avatarNegotiated = false
    @Volatile private var opusDecoder: OpusAudioDecoder? = null
    @Volatile private var stopped = false
    @Volatile private var muted = false
    private var tools = OpenTools()
    /** What the speaker played of the reply arriving now, for the extension (`playout`, #33179); under [lock]. */
    private val playout = VoicePlayoutReport()
    private var playoutJob: Job? = null
    @Volatile private var playoutFeature = false
    @Volatile private var outputRate = 24_000

    private val posterLoader = VoiceAvatarPosterLoader(
        scope = scope,
        cacheKey = posterCacheKey,
        fetchPoster = { version, ifNoneMatch ->
            extensions.avatarPoster(extensionId, version = version, ifNoneMatch = ifNoneMatch, manager = manager)
        },
        decodePoster = decodePoster,
        onState = { avatarController.onPosterStateChanged() },
    )

    private val avatarController: VoiceAvatarController = VoiceAvatarController(
        scope = scope,
        initialMode = initialAvatarMode,
        initialDeviceVideoAllowed = initialDeviceVideoAllowed,
        initialPageVisible = initialPageVisible,
        sendControl = { frame -> if (!stopped) socket?.send(frame) },
        openVideoSocket = { callToken, videoListener ->
            extensions.connectAvatar(extensionId, callToken, videoListener, manager)
        },
        playhead = { audio.playhead() },
        posterLoader = posterLoader,
        decoderFactory = videoDecoderFactory,
        nowMs = nowMs,
        onSnapshot = { snap ->
            if (!stopped) mutable.update { if (it.avatar == snap) it else it.copy(avatar = snap) }
        },
    )

    private val listener = object : VoiceSocketListener {
        override fun onOpen() {
            synchronized(lock) { opened = true }
            sendStart()
        }

        override fun onText(text: String) {
            if (!stopped) VoiceEvent.parse(text)?.let(::handle)
        }

        override fun onBinary(bytes: ByteArray) {
            if (stopped || !synchronized(lock) { audible }) return
            if (!avatarNegotiated) {
                audio.play(bytes)
                synchronized(lock) { playout.add(bytes.size / 2.0 / outputRate) }
                watchPlayout()
                return
            }
            when (val frame = VoiceAvatarWire.parseAudioFrame(bytes)) {
                is AvatarAudioFrame.Pcm -> {
                    avatarController.onPcmAudioArrived()
                    if (frame.bytes.isNotEmpty()) audio.play(frame.bytes)
                }
                is AvatarAudioFrame.Opus -> {
                    val packet = frame.packet
                    if (avatarController.shouldDropOpus(packet.stamp.gen)) return
                    val decoded = opusDecoder?.decode(packet) ?: return
                    if (stopped || avatarController.shouldDropOpus(packet.stamp.gen)) return
                    if (decoded.silencePcm.isNotEmpty()) audio.play(decoded.silencePcm)
                    avatarController.onOpusAudioArrived(decoded.stamp)
                    if (decoded.pcm.isNotEmpty()) audio.playTimed(decoded.pcm, decoded.stamp)
                }
                AvatarAudioFrame.Unknown -> Unit
            }
        }

        override fun onClosed(code: Int, reason: String) = end(closeMessage(code, reason, live(), text))

        override fun onFailure(error: Throwable, status: Int?) = end(connectFailure(error, status, live(), text))
    }

    private val microphone = object : VoiceAudio.Listener {
        override fun onFrame(pcm: ByteArray, length: Int, level: Float) {
            if (stopped) return
            // Muted still sends: silence, so the extension's turn taking keeps running.
            if (muted) pcm.fill(0, 0, length)
            socket?.send(pcm, 0, length)
            heard.value = smoothLevel(heard.value, if (muted) 0f else level)
        }

        override fun onSpeaking(speaking: Boolean) {
            if (stopped) return
            avatarController.onAudioPlaying(speaking)
            mutable.update { if (it.speaking == speaking) it else it.copy(speaking = speaking) }
        }

        override fun onMicrophoneLost() = end(text.microphone)
    }

    fun start() {
        val connected = try {
            extensions.connect(extensionId, listener, manager)
        } catch (error: Exception) {
            // No route or a pairing that just changed: the same as a socket that would not open.
            end(connectFailure(error, null, live = false, text = text))
            return
        }
        val late = synchronized(lock) {
            if (stopped) true else { socket = connected; false }
        }
        if (late) connected.close(1000, "bye") else sendStart()
    }

    /** The start frame goes first, once the socket is open; the socket can open before [start] has it in hand. */
    private fun sendStart() {
        val targetSocket = synchronized(lock) {
            val open = socket
            if (stopped || !opened || started || open == null) return
            started = true
            open
        }
        targetSocket.send(startFrame(voice, model, protocol = protocol, target = target, avatar = avatarOffer))
    }

    private fun live() = state.value.phase == VoiceState.Phase.Live

    private fun handle(event: VoiceEvent) {
        when (event) {
            is VoiceEvent.Ready -> begin(event)
            is VoiceEvent.Clear -> {
                reportPlayout(force = true) // what was heard of the reply the extension cut off
                stopPlayout()
                if (synchronized(lock) { audible }) {
                    audio.clear()
                    opusDecoder?.reset()
                }
                avatarController.onClear(event.gen)
            }
            is VoiceEvent.Avatar -> avatarController.onAvatarStatus(event.status)
            is VoiceEvent.Reply -> {
                if (event.started) {
                    stopPlayout()
                    // The avatar's voice plays on its own clock, which its pictures follow: not reported.
                    synchronized(lock) { playout.begin(event.id.takeIf { playoutFeature && !avatarNegotiated }) }
                } else {
                    avatarController.onReplyEnded()
                }
            }
            is VoiceEvent.Transcript -> mutable.update { it.copy(lines = it.lines.with(event)) }
            is VoiceEvent.Tool -> {
                tools = tools.with(event, text.working)
                val current = tools.current
                mutable.update { it.copy(tool = current) }
            }
            is VoiceEvent.Error -> {
                val message = event.message ?: text.error
                mutable.update { it.copy(error = message) }
                if (event.fatal) end(message)
            }
        }
    }

    /** The extension is ready: only now do the microphone and the player start. */
    private fun begin(ready: VoiceEvent.Ready) {
        val hasAvatar = VoiceAvatarWire.FEATURE in ready.features && ready.avatar != null
        synchronized(lock) {
            if (stopped || audible) return
            audible = true
            avatarNegotiated = hasAvatar
            playoutFeature = PlayoutFeature in ready.features
            outputRate = ready.outputRate
        }
        val ok = try { audio.start(ready.inputRate, ready.outputRate, microphone) } catch (_: Exception) { false }
        if (!ok) {
            end(text.microphone)
            return
        }
        if (hasAvatar) {
            opusDecoder = opusDecoderFactory(ready.outputRate)
        }
        mutable.update {
            if (it.phase == VoiceState.Phase.Connecting && !stopped) {
                it.copy(phase = VoiceState.Phase.Live, mustTapToInterrupt = ready.streamingTts)
            } else it
        }
        avatarController.onReady(ready)
    }

    fun setMuted(on: Boolean) {
        if (stopped) return
        muted = on
        mutable.update { it.copy(muted = on) }
    }

    /** Changes the avatar display mode (`Full` / `Side` / `Voice`). */
    fun setAvatarMode(mode: VoiceAvatarMode) {
        if (!stopped) avatarController.setMode(mode)
    }

    /** Updates page visibility and device video eligibility (battery saver / reduced motion). */
    fun setAvatarVisibility(pageVisible: Boolean, deviceVideoAllowed: Boolean) {
        if (!stopped) avatarController.setVisibility(pageVisible = pageVisible, deviceVideoAllowed = deviceVideoAllowed)
    }

    /** Attaches or detaches the [Surface] receiving decoded H.264 avatar video frames. */
    fun attachAvatarSurface(surface: Surface?) {
        if (!stopped) avatarController.attachSurface(surface)
    }

    /** Stops the answer being said (the same as talking over it, without having to). */
    fun interrupt() {
        if (stopped) return
        reportPlayout(force = true) // what was heard of the reply, before it is cut off
        stopPlayout()
        if (synchronized(lock) { audible }) {
            audio.clear()
            opusDecoder?.reset()
        }
        avatarController.onClear(null)
        socket?.send(InterruptFrame)
    }

    /** Sends what the speaker played of the reply arriving now, when it moved ([force]: before an interrupt or a clear). */
    private fun reportPlayout(force: Boolean = false) {
        val pending = audio.pending() ?: return
        val frame = synchronized(lock) { if (audible) playout.report(pending, force) else null } ?: return
        if (!stopped) socket?.send(frame)
    }

    /** Reports the reply's playout every [PlayoutReportMs] while it has voice left to play, and once it played out. */
    private fun watchPlayout() {
        synchronized(lock) {
            if (!playout.active || playoutJob?.isActive == true) return
            playoutJob = scope.launch {
                do {
                    delay(PlayoutReportMs)
                    reportPlayout()
                } while (!stopped && (audio.pending() ?: 0.0) > 0.0 && synchronized(lock) { playout.active })
            }
        }
    }

    /** Nothing more is reported of the reply (cut off, or the call ended). */
    private fun stopPlayout() = synchronized(lock) {
        playoutJob?.cancel()
        playoutJob = null
        playout.reset()
    }

    fun stop() {
        stopPlayout()
        val (targetSocket, playing, decoderToClose) = synchronized(lock) {
            if (stopped) return
            stopped = true
            val dec = opusDecoder
            opusDecoder = null
            Triple(socket, audible, dec)
        }
        avatarController.stop()
        decoderToClose?.close()
        targetSocket?.close(1000, "bye")
        if (playing) audio.stop()
        ownedScope?.cancel()
        heard.value = 0f
        mutable.update { it.copy(phase = VoiceState.Phase.Ended, speaking = false) }
    }

    /** Ends the conversation; [error] says why, unless it had already ended or something said why before. */
    private fun end(error: String?) {
        if (!stopped && error != null) mutable.update { it.copy(error = error) }
        stop()
    }
}

/** How often a call reports what it played of a reply while that reply plays (`playout`, docs/assistant/voice.md 3.2). */
private const val PlayoutReportMs = 500L
