package persona.feature.terminal

import android.util.Log
import androidx.annotation.StringRes
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import persona.core.contracts.*
import persona.core.contracts.api.*
import persona.core.terminal.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*

/**
 * Driving the terminal: not (Watching), asked (Starting), its stream at the phone's size (Active), another program holds
 * it (Busy), or — a terminal no host streams, Orca's — fitted to the phone's size and read by screen, keys through
 * `/keys` (Fitted, docs/integrations/terminal.md "32. Orca terminals at the phone's size").
 */
enum class TerminalControl { Watching, Starting, Active, Busy, Fitted }

/** What the notice above the terminal says about the stream; the page shows it in its language. */
enum class TerminalNote(@StringRes val text: Int) {
    Offline(R.string.terminal_note_offline), NoTerminal(R.string.terminal_note_no_terminal),
    ReadFailed(R.string.terminal_note_read_failed), Disconnected(R.string.terminal_note_disconnected),
    StreamStopped(R.string.terminal_note_stream_stopped), Busy(R.string.terminal_note_busy),
    Unsupported(R.string.terminal_note_unsupported), TakenOver(R.string.terminal_note_taken),
}

/** What the hub said about driving the terminal: a screen read does not clear it (a fitted terminal taken back). */
private val controlNotes = setOf(TerminalNote.Busy, TerminalNote.Unsupported, TerminalNote.TakenOver)

/**
 * Brings back a session that isn't running ("Resume session", #4345): a Claude Code session in a terminal engine resumes
 * in the shell it left, or a new tab when that shell is gone, with what it ran with.
 */
interface TerminalResumer {
    fun canResume(key: SessionKey): Boolean
    /** A stopped Agent can resume even while its retained shell streams successfully. */
    fun isStopped(key: SessionKey): Boolean = false
    /** Returns once the agent is up; throws [TerminalResumeFailed] with the hub's words, or anything else when it can't tell. */
    suspend fun resume(key: SessionKey)
}
class TerminalResumeFailed(override val message: String) : Exception(message)

/** One-off messages for the shell's feedback. */
enum class TerminalNotice(@StringRes val text: Int) { KeysNotSent(R.string.terminal_notice_keys_not_sent) }
data class TerminalUiState(
    val lines: List<TermRow> = emptyList(), val cols: Int = 0, val rows: Int = 0,
    val cursor: TerminalCursor? = null, val control: TerminalControl = TerminalControl.Watching,
    val loaded: Boolean = false, val online: Boolean = false, val note: TerminalNote? = null,
    val marked: String = "", val modifiers: Map<TerminalModifiers.Key, ModifierState> = emptyMap(),
    val streaming: Boolean = false,
    /** Where the live screen starts in [lines]: the rows above it scrolled off while the phone drove the terminal. */
    val screenStart: Int = 0,
    /** Driving it, a drag is herdr's mouse wheel (feature terminal_scroll); without it a drag scrolls what the phone kept. */
    val wheel: Boolean = false,
    /** The terminal's font size in dp ([TerminalFontSize]). */
    val fontSize: Float = TerminalFontSize.DEFAULT,
    /** What the user chose last: "Take over" or "Read-only" (kept on the phone, [TerminalPreferences.drive]). */
    val drive: Boolean = true,
    /** The session isn't running and [TerminalResumer] can bring it back. */
    val resumable: Boolean = false,
    /** Resume session is on its way: the hub answers once the agent is up (up to a couple of minutes). */
    val resuming: Boolean = false,
    /** The size the computer gave the terminal for the phone while [TerminalControl.Fitted]. */
    val fit: TerminalSize? = null,
    /** The hub fitted this terminal to the phone before: "Read-only" can take it again although nothing streams. */
    val fittable: Boolean = false,
    /** Terminal canvas theme: dark (default), light, or follow the app's appearance. */
    val themeMode: TerminalThemeMode = TerminalThemeMode.DEFAULT,
    /** Terminal cursor shape: block, underline, or bar. */
    val cursorStyle: TerminalCursorStyle = TerminalCursorStyle.DEFAULT,
    /** Whether the terminal cursor blinks while attached (automatically paused under Reduce Motion). */
    val cursorBlink: Boolean = false,
    /** Whether touch taps and drags forward mouse clicks/scroll wheel to the driven program. */
    val mouseReporting: Boolean = true,
    /** Device-local saved command macros (never uploaded to the hub). */
    val savedCommands: List<String> = SavedCommands.SHELL_DEFAULTS,
) {
    /** The phone drives the pane at its own size (or is about to): keys go straight into the stream. */
    val driving: Boolean get() = control == TerminalControl.Active && online

    /** The terminal has the phone's size while the phone reads its screen; keys go through `/keys`. */
    val fitted: Boolean get() = control == TerminalControl.Fitted && online

    /**
     * True when the terminal is offline, held by another program, or in streaming read-only mode where
     * macro execution and line-box sending should stay disabled until the user takes control.
     * Legacy non-streaming hubs (`streaming == false`) have no take-over control, so a stored `drive = false`
     * preference never locks them out.
     */
    val isReadOnly: Boolean
        get() = !online ||
            control == TerminalControl.Busy ||
            note == TerminalNote.TakenOver ||
            (streaming && !driving)
}

class TerminalViewModel internal constructor(
    val key: SessionKey,
    private val transport: TerminalTransport,
    private val parserDispatcher: CoroutineDispatcher = Dispatchers.Default,
    private val preferences: TerminalPreferences = MemoryTerminalPreferences(),
    private val resumer: TerminalResumer? = null,
    private val frames: TerminalFrames,
) : ViewModel() {
    constructor(
        key: SessionKey,
        transport: TerminalTransport,
        parserDispatcher: CoroutineDispatcher = Dispatchers.Default,
        preferences: TerminalPreferences = MemoryTerminalPreferences(),
        resumer: TerminalResumer? = null,
    ) : this(key, transport, parserDispatcher, preferences, resumer, TerminalFrames(
        shadowEnabled = BuildConfig.TERMINAL_VT_SHADOW,
        nativeEnabled = { preferences.nativeVtEnabled },
        reportShadow = { counts ->
            if (counts.comparedFrames == 1L || counts.comparedFrames % 120 == 0L) {
                Log.d("TerminalVtShadow", counts.toString())
            }
        },
    ))

    private val _state = MutableStateFlow(
        TerminalUiState(
            fontSize = preferences.fontSize,
            drive = preferences.drive,
            themeMode = preferences.themeMode,
            cursorStyle = preferences.cursorStyle,
            cursorBlink = preferences.cursorBlink,
            mouseReporting = preferences.mouseReporting,
            savedCommands = SavedCommands.resolve(preferences.savedCommands),
        ),
    )
    val state = _state.asStateFlow()
    private val _notices = MutableSharedFlow<TerminalNotice>(extraBufferCapacity = 4)
    /** One-off messages for the shell's feedback (a key that did not go out); the page's notice is the stream's state. */
    val notices = _notices.asSharedFlow()
    private val _resumeFailures = MutableSharedFlow<String?>(extraBufferCapacity = 1)
    /** Resume session failed: the hub's words, or null when it gave none. */
    val resumeFailures = _resumeFailures.asSharedFlow()
    private val modifiers = TerminalModifiers()
    private val legacyKeys = KeyBatcher()
    private var legacySending: Job? = null
    private var phone: TerminalSize? = null
    private var wanted = preferences.drive
    private var subscribed = false
    /** Hub page presence survives an unsupported stream until this page leaves. */
    private var viewing = false
    private var running = false
    private var unsupported = false
    /** The hub fitted this terminal to the phone on this page (it streams nothing: taking it again fits it again). */
    private var fittable = false
    /** The last subscription asked for the fit along with control. */
    private var askedFit = false
    private var resize: Job? = null
    private var retryAt = 0L
    private var failures = 0
    private var pollAt = 0L
    private var revision = 0
    private var appliedPhone: TerminalSize? = null
    private val now get() = System.nanoTime() / 1_000_000

    override fun onCleared() { frames.close() }

    /** The destination runs this only while STARTED; cancellation releases control before returning. */
    suspend fun run(): Unit = coroutineScope {
        check(!running)
        running = true
        frames.reopen()
        unsupported = false; retryAt = 0 // a retained page registers again when it becomes visible
        val receiver = launch(start = CoroutineStart.UNDISPATCHED) {
            transport.events.collect { event ->
                when (event) {
                    is TerminalEvent -> if (event.machineId == key.machineId && event.sessionId == key.sessionId) receive(event)
                    is TerminalControlEvent -> if (event.machineId == key.machineId && event.sessionId == key.sessionId) control(event)
                    is Hello -> { subscribed = false; viewing = false; unsupported = false; retryAt = 0 }
                    else -> Unit
                }
            }
        }
        try {
            while (isActive) {
                val online = transport.connection.value == ConnectionState.Online
                _state.update { it.copy(online = online, wheel = "terminal_scroll" in transport.features.value,
                    resumable = online && (it.note == TerminalNote.NoTerminal || resumer?.isStopped(key) == true) && resumer?.canResume(key) == true) }
                if (!online) {
                    subscribed = false; viewing = false
                    _state.update { it.copy(control = TerminalControl.Watching, note = TerminalNote.Offline) }
                } else if ("terminal_stream" in transport.features.value && !unsupported) {
                    if (!subscribed && now >= retryAt) subscribe()
                } else {
                    if (!viewing && now >= retryAt) subscribe()
                    if (now < pollAt) { delay(250); continue }
                    val version = revision
                    // A fitted terminal is read by screen too, at the phone's size: it stays fitted (and the question whether
                    // to take one from Orca's phone app stays up).
                    _state.update { it.copy(control = if (it.control == TerminalControl.Fitted || it.control == TerminalControl.Busy) it.control
                        else TerminalControl.Watching, streaming = false) }
                    try {
                        val screen = transport.screen(key)
                        val lines = withContext(parserDispatcher) {
                            TerminalGrid.rows(screen.text).let { rows -> rows.take(TerminalText.shownRows(rows)) }
                        }
                        // Reading the screen is said under the title ("Updates every second"), as iOS does: a card above the terminal
                        // with a "Retry" that only brought it back said it a second time, and changed the terminal's height.
                        // What the hub said about driving it (taken back, busy) stays until the user acts on it.
                        if (version == revision) _state.update { it.copy(lines = lines, cols = lines.maxOfOrNull { row -> row.size } ?: 0,
                            rows = lines.size, cursor = null, screenStart = 0, loaded = true,
                            note = if (screen.status == "offline") TerminalNote.NoTerminal else it.note?.takeIf { note -> note in controlNotes }) }
                        pollAt = now + 1000
                    } catch (e: CancellationException) { throw e }
                    catch (_: Exception) { failed(TerminalNote.ReadFailed); pollAt = retryAt }
                }
                delay(250)
            }
        } finally {
            receiver.cancel()
            resize?.cancel(); revision++
            transport.unsubscribe(key)
            running = false; subscribed = false; viewing = false; appliedPhone = null
            // The pane goes back to the computer's size: what scrolled off at the phone's size goes with it.
            frames.forgetScrollback()
            TerminalModifiers.Key.entries.forEach { modifiers[it] = ModifierState.OFF }
            _state.update { it.copy(control = TerminalControl.Watching, marked = "", modifiers = emptyMap(), fit = null) }
        }
    }

    fun grid(size: TerminalSize) {
        if (phone == size) return
        phone = size
        resize?.cancel()
        if (appliedPhone == null) return
        resize = viewModelScope.launch {
            delay(250)
            if (running && subscribed && wanted && _state.value.control in listOf(TerminalControl.Active, TerminalControl.Starting)) {
                if (transport.input(key, size = size)) appliedPhone = size else disconnectedInput()
            }
        }
    }

    /**
     * Only watch: mirror the pane at the computer's size. [remember] keeps the choice for the next terminal (the "Read-only"
     * of the top bar); the "Read-only" of the "Take over the terminal?" prompt is for this time only.
     */
    fun watch(remember: Boolean = true) {
        if (remember) remember(false)
        // A terminal fitted to the phone streams nothing: the hub hears "only watching" here, which gives the computer's
        // size back (a plain resubscribe would be skipped while the page still reads the screen).
        val fitted = unsupported && fittable && _state.value.control in listOf(TerminalControl.Fitted, TerminalControl.Starting)
        wanted = false; revision++; resize?.cancel(); frames.forget(); frames.forgetScrollback(); appliedPhone = null
        _state.update { it.copy(control = TerminalControl.Watching, marked = "", note = null, fit = null) }
        subscribed = false; retryAt = 0
        if (!running || !_state.value.online) return
        if (fitted) {
            if (transport.subscribe(key, null, 0, null)) viewing = true
        } else subscribe()
    }
    fun takeOver(force: Boolean = false) {
        if (!running || !_state.value.online) return
        remember(true)
        wanted = true; revision++; frames.forget(); retryAt = 0
        subscribe(force)
    }
    fun retry() { subscribed = false; retryAt = 0; pollAt = 0; failures = 0; _state.update { it.copy(note = null, resumable = false) } }

    /** Resume session: on success the terminal connects at once to the new tab; on failure the hub's error is shown. */
    fun resume() {
        val resumer = resumer ?: return
        if (_state.value.resuming || !_state.value.resumable) return
        _state.update { it.copy(resuming = true) }
        viewModelScope.launch {
            val failure = try { resumer.resume(key); null }
                catch (e: CancellationException) { throw e }
                catch (e: TerminalResumeFailed) { e.message }
                catch (_: Exception) { "" }
            _state.update { it.copy(resuming = false) }
            if (failure == null) retry() else _resumeFailures.tryEmit(failure.ifBlank { null })
        }
    }
    fun marked(text: String) { _state.update { it.copy(marked = text) } }

    /** A size step up or down, kept on the phone; the view lays out the new grid and a driven pane follows it. */
    fun font(up: Boolean) {
        val size = TerminalFontSize.next(_state.value.fontSize, up)
        if (size == _state.value.fontSize) return
        preferences.fontSize = size
        _state.update { it.copy(fontSize = size) }
    }

    fun setThemeMode(mode: TerminalThemeMode) {
        if (mode == _state.value.themeMode) return
        preferences.themeMode = mode
        _state.update { it.copy(themeMode = mode) }
    }

    fun setCursorStyle(style: TerminalCursorStyle) {
        if (style == _state.value.cursorStyle) return
        preferences.cursorStyle = style
        _state.update { it.copy(cursorStyle = style) }
    }

    fun setCursorBlink(blink: Boolean) {
        if (blink == _state.value.cursorBlink) return
        preferences.cursorBlink = blink
        _state.update { it.copy(cursorBlink = blink) }
    }

    fun setMouseReporting(enabled: Boolean) {
        if (enabled == _state.value.mouseReporting) return
        preferences.mouseReporting = enabled
        _state.update { it.copy(mouseReporting = enabled) }
    }

    fun addSavedCommand(raw: String) {
        val next = SavedCommands.add(_state.value.savedCommands, raw) ?: return
        preferences.savedCommands = next
        _state.update { it.copy(savedCommands = next) }
    }

    fun updateSavedCommand(index: Int, raw: String) {
        val next = SavedCommands.update(_state.value.savedCommands, index, raw) ?: return
        preferences.savedCommands = next
        _state.update { it.copy(savedCommands = next) }
    }

    fun removeSavedCommand(index: Int) {
        val next = SavedCommands.remove(_state.value.savedCommands, index)
        preferences.savedCommands = next
        _state.update { it.copy(savedCommands = next) }
    }

    fun moveSavedCommand(index: Int, delta: Int) {
        val next = SavedCommands.move(_state.value.savedCommands, index, delta)
        if (next == _state.value.savedCommands) return
        preferences.savedCommands = next
        _state.update { it.copy(savedCommands = next) }
    }

    fun resetSavedCommands() {
        preferences.savedCommands = null
        _state.update { it.copy(savedCommands = SavedCommands.SHELL_DEFAULTS) }
    }

    /**
     * Types a saved command macro into the terminal, optionally pressing Enter when [run] is true.
     * Uses an unmodified Enter so sticky Ctrl/Alt/Shift modifiers never hijack or get consumed by macro execution.
     * Refuses while read-only or offline so watching panes cannot be accidentally driven.
     */
    fun sendSavedCommand(rawCommand: String, run: Boolean): Boolean {
        if (_state.value.isReadOnly || !canType()) return false
        val sanitized = sanitizeCommandForTerminalPaste(rawCommand, multiline = false)
        if (sanitized.isEmpty()) return false
        val typed = pasteCommandWithoutEnter(sanitized, multiline = false)
        if (typed && run) sendRawEnter()
        return typed
    }

    /**
     * Sends a prepared [TerminalLineBoxPayload] (single-line, multi-line, or masked secret) to the terminal.
     * Respects read-only protection, wraps multi-line payloads atomically when driving, uses an unmodified Enter
     * so sticky modifiers never interfere, and never logs secret text.
     */
    internal fun sendLineBox(payload: TerminalLineBoxPayload): Boolean {
        if (_state.value.isReadOnly || !canType() || payload.text.isEmpty()) return false
        val typed = if (payload.isSecret) {
            if (canDrive()) {
                if (!transport.input(key, payload.text)) {
                    disconnectedInput()
                    false
                } else true
            } else {
                legacy(TerminalInputEvent.Text(payload.text))
                true
            }
        } else if (payload.multiline) {
            pasteCommandWithoutEnter(payload.text, multiline = true)
        } else {
            pasteCommandWithoutEnter(payload.text, multiline = false)
        }
        if (typed && payload.sendEnter) {
            sendRawEnter()
        }
        return typed
    }

    /** Sends a plain Enter key without applying or consuming active sticky key-bar modifiers. */
    private fun sendRawEnter() {
        if (!canType()) return
        emit(TerminalInputEvent.Key("enter"))
    }
    fun modifier(key: TerminalModifiers.Key, action: String, quick: Boolean = false) {
        when (action) { "tap" -> modifiers.tap(key, quick); "hold" -> modifiers.hold(key); "release" -> modifiers.release(key) }
        publishModifiers()
    }
    fun type(text: String) {
        if (!canType()) return
        // Keep a multiline paste atomic so bracketed-paste boundaries cannot be interleaved.
        if (!modifiers.active || text.any { it == '\n' || it == '\r' }) emit(TerminalInputEvent.Text(text))
        else text.codePoints().toArray().forEach { cp ->
            emit(modifiers.typed(String(Character.toChars(cp))))
            modifiers.pressed()
        }
        modifiers.pressed(); publishModifiers()
    }

    /**
     * Types a prepared command from chat ("Put in terminal") without ever pressing Enter or applying sticky
     * modifiers. Multi-line commands require an active stream ([canDrive]) so they are always sent atomically
     * inside a single bracketed-paste sequence (`ESC[200~ … ESC[201~`).
     */
    fun pasteCommandWithoutEnter(rawText: String, multiline: Boolean): Boolean {
        val sanitized = sanitizeCommandForTerminalPaste(rawText, multiline)
        if (sanitized.isEmpty() || !canType()) return false
        if (multiline || sanitized.any { it == '\n' || it == '\r' }) {
            if (!canDrive()) return false
            val payload = TerminalKeyBytes.text(sanitized)
            if (!transport.input(key, payload)) {
                disconnectedInput()
                return false
            }
            return true
        }
        if (canDrive()) {
            if (!transport.input(key, sanitized)) {
                disconnectedInput()
                return false
            }
            return true
        }
        legacy(TerminalInputEvent.Text(sanitized))
        return true
    }
    fun press(key: String) {
        if (!canType()) return
        // ⌃C is a key of its own (iOS, the old app): the modifiers that are on neither add to it nor get used up by it.
        if (key == "ctrl+c") { emit(TerminalInputEvent.Key(key)); return }
        emit(TerminalInputEvent.Key(modifiers.apply(key)))
        modifiers.pressed(); publishModifiers()
    }
    fun hardware(key: String) { if (canType()) emit(TerminalInputEvent.Key(key)) }
    fun wheel(lines: Int, at: TerminalCellPosition) {
        if (_state.value.mouseReporting && lines != 0 && canDrive() && "terminal_scroll" in transport.features.value &&
            !transport.input(key, scroll = lines, at = at)) disconnectedInput()
    }
    fun click(at: TerminalCellPosition) {
        if (_state.value.mouseReporting && canDrive() && "terminal_click" in transport.features.value && !transport.input(key, click = at)) disconnectedInput()
    }

    /** What the "Select text" page shows: the rows kept while driving and the screen, as plain text. */
    fun screenText(): String = TerminalText.plain(_state.value.lines)

    /** Typing works whenever the hub is reachable: into the stream while driving, through `/keys` otherwise. */
    private fun canType() = running && _state.value.online && transport.connection.value == ConnectionState.Online
    private fun canDrive() = canType() && _state.value.control == TerminalControl.Active

    private fun emit(event: TerminalInputEvent) {
        if (canDrive()) when (event) {
            is TerminalInputEvent.Text -> send(TerminalKeyBytes.text(event.text))
            is TerminalInputEvent.Key -> TerminalKeyBytes.encode(event.key)?.let(::send)
        } else legacy(event)
    }
    private fun send(text: String) { if (!transport.input(key, text)) disconnectedInput() }

    /**
     * Watching the pane or reading its screen, keys go through `POST …/keys` (every hub and node has it): one request
     * on the way at a time, what is typed meanwhile rides in the next ([KeyBatcher]: text first, then keys; a
     * backspace takes back text not sent yet). The screen is read again right after, so the echo shows.
     */
    private fun legacy(event: TerminalInputEvent) {
        legacyKeys.push(event)
        if (legacySending?.isActive == true) return
        legacySending = viewModelScope.launch {
            while (true) {
                val request = legacyKeys.take() ?: break
                try {
                    transport.keys(key, request.keys, request.text)
                    pollAt = 0
                } catch (e: CancellationException) { throw e }
                catch (_: Exception) {
                    // Later keys would land out of context (an Enter after lost text): drop them with it.
                    while (legacyKeys.take() != null) Unit
                    _notices.tryEmit(TerminalNotice.KeysNotSent)
                }
            }
        }
    }
    private fun disconnectedInput() {
        _state.update { it.copy(control = TerminalControl.Watching, note = TerminalNote.Disconnected) }; subscribed = false
    }
    private fun publishModifiers() { _state.update { it.copy(modifiers = TerminalModifiers.Key.entries.associateWith { key -> modifiers[key] }) } }
    private fun remember(drive: Boolean) {
        if (preferences.drive != drive) preferences.drive = drive
        _state.update { it.copy(drive = drive) }
    }

    private fun subscribe(force: Boolean = false) {
        val features = transport.features.value
        val stream = "terminal_stream" in features && !unsupported
        // A terminal no host streams that the hub fitted to the phone before (Orca's) is taken again by fitting it.
        val fit = wanted && "terminal_control" in features && "terminal_fit" in features
        val refit = !stream && fit && fittable
        if (!stream && viewing && !refit) return
        val drive = stream && wanted && "terminal_control" in features || refit
        val size = if (drive) phone ?: return else null
        val sent = if (size != null && fit) transport.subscribeFit(key, frames.epoch, frames.seq, size, force)
            else transport.subscribe(key, frames.epoch, frames.seq, size, drive && force)
        if (sent) {
            viewing = true; subscribed = stream || refit; appliedPhone = size; askedFit = size != null && fit
            _state.update {
                val control = if (!drive) TerminalControl.Watching
                    else if (it.control == TerminalControl.Active) TerminalControl.Active else TerminalControl.Starting
                // Taking over and watching by choice say so in the title, not in a notice above the terminal: a notice
                // coming and going changes the terminal's height, and a driven pane lays itself out again each time.
                it.copy(streaming = stream, control = control, note = null)
            }
        }
    }
    private suspend fun receive(frame: TerminalEvent) {
        if (!subscribed) return
        if (frame.error != null) {
            subscribed = false; unsupported = frame.unsupported; frames.forget()
            // Orca's own phone app has the terminal (busy, asked with fit): nothing streams it either, so the question
            // stays up and its "Take over" fits it.
            val busy = frame.unsupported && _state.value.control == TerminalControl.Busy
            if (busy && askedFit) fittable = true
            _state.update { it.copy(control = if (busy) TerminalControl.Busy else TerminalControl.Watching, fit = null, fittable = fittable) }
            // A fitted terminal let go (taken back, the lease): read by screen as before, which is no failure; what the
            // hub said about it stays.
            if (frame.unsupported && (fittable || busy)) return
            failed(if (frame.error?.contains("not running") == true) TerminalNote.NoTerminal else TerminalNote.StreamStopped)
            return
        }
        val version = revision
        val keep = _state.value.control in listOf(TerminalControl.Active, TerminalControl.Starting)
        val result = withContext(parserDispatcher) { frames.apply(frame, keep) }
        if (version != revision) { frames.forget(); return }
        when (result) {
            TerminalFrames.Result.Gap -> { subscribed = false; subscribe() }
            TerminalFrames.Result.Duplicate -> Unit
            TerminalFrames.Result.Applied -> {
                failures = 0
                val view = frames.view()
                // Mirrored, the pane's empty rows under its last text are not drawn: the view follows the last line.
                val shown = if (keep) view.lines else view.lines.take(TerminalText.shownRows(view.lines, view.cursor?.row))
                _state.update { it.copy(lines = shown, cols = view.cols, rows = view.rows, screenStart = view.screenStart,
                    cursor = view.cursor, loaded = true,
                    note = if (it.control == TerminalControl.Active) null else it.note) }
            }
        }
    }
    private fun control(event: TerminalControlEvent) {
        if (!subscribed) return
        when (event.state) {
            "active" -> if (wanted) _state.update { it.copy(control = TerminalControl.Active, note = null) }
            // No stream comes: the screen is read at the phone's size now, keys go through /keys (one fit per drive: a
            // later size of the view does not fit it again).
            "fitted" -> if (wanted) {
                unsupported = true; fittable = true; frames.forget(); frames.forgetScrollback(); pollAt = 0
                val size = runCatching { TerminalSize(event.cols ?: 0, event.rows ?: 0) }.getOrNull() ?: phone
                _state.update { it.copy(control = TerminalControl.Fitted, fit = size, fittable = true, streaming = false, note = null) }
            } else if (transport.subscribe(key, null, 0, null)) viewing = true // asked for, but only watching now
            "busy" -> { wanted = false; frames.forgetScrollback(); _state.update { it.copy(control = TerminalControl.Busy, note = TerminalNote.Busy) } }
            else -> {
                wanted = false; resize?.cancel(); frames.forgetScrollback()
                _state.update { it.copy(control = TerminalControl.Watching, marked = "", fit = null,
                    note = if (event.state == "unsupported") TerminalNote.Unsupported else TerminalNote.TakenOver) }
            }
        }
    }
    private fun failed(note: TerminalNote) {
        failures++
        retryAt = now + minOf(15_000L, 1000L shl minOf(failures - 1, 4))
        _state.update { it.copy(note = note, loaded = true) }
    }
}
