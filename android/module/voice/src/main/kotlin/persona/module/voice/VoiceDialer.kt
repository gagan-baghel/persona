package persona.module.voice

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.api.HubExtension

/**
 * A call pressed from the new-chat composer while its conversation is opening (docs/assistant/voice.md §6.14,
 * aligned with web `dialing.ts`).
 */
internal data class VoiceDialingState(
    val id: Long,
    /** Assistant display name shown while dialing. */
    val label: String,
    /** Epoch millis when Call was tapped; used to switch subtitle to "Still opening…" after [VOICE_DIALING_SLOW_MS]. */
    val sinceMs: Long,
)

/**
 * State machine for calling Persona from the new-chat page:
 * - Enters the "Calling…" state immediately on tap, with no premature client timeout so cold starts over 20 s
 *   still connect.
 * - Cancelling clears the dialing state at once and invalidates the in-flight attempt so even if the conversation
 *   creation request settles later, no call is ever started.
 * - If conversation creation fails or returns null, clears the dialing state cleanly with nothing left calling.
 * - On success while still wanted, opens [VoiceRoute] bound explicitly to the created `{machine_id, session_id}`
 *   target for protocol 2.
 */
internal class VoiceDialer(
    private val scope: CoroutineScope,
    private val clock: () -> Long = System::currentTimeMillis,
) {
    private val mutable = MutableStateFlow<VoiceDialingState?>(null)
    val state: StateFlow<VoiceDialingState?> = mutable.asStateFlow()

    private var nextId = 0L
    private var job: Job? = null

    fun dial(
        label: String,
        extension: HubExtension,
        openConversation: suspend (wanted: () -> Boolean) -> SessionKey?,
        onConnect: (VoiceRoute) -> Unit,
    ): VoiceDialingState {
        cancel()
        val id = ++nextId
        val started = VoiceDialingState(id = id, label = label, sinceMs = clock())
        mutable.value = started
        val wanted: () -> Boolean = { mutable.value?.id == id }
        val manager = extension.manager?.trim()?.takeIf(String::isNotEmpty)
        job = scope.launch {
            try {
                val created = openConversation(wanted)
                if (created != null && wanted()) {
                    mutable.value = null
                    job = null
                    onConnect(
                        VoiceRoute(
                            extensionId = extension.id,
                            title = extension.name,
                            manager = manager,
                            targetMachineId = created.machineId,
                            targetSessionId = created.sessionId,
                        ),
                    )
                } else if (mutable.value?.id == id) {
                    mutable.value = null
                    job = null
                }
            } catch (cancelled: CancellationException) {
                if (mutable.value?.id == id) mutable.value = null
                throw cancelled
            } catch (_: Exception) {
                if (mutable.value?.id == id) {
                    mutable.value = null
                    job = null
                }
            }
        }
        return started
    }

    /** Immediately aborts an in-flight dial so no call starts even if the open request finishes afterwards. */
    fun cancel() {
        mutable.value = null
        val active = job
        job = null
        active?.cancel()
    }

    /** Tears down this dialer when the owning pairing ends. */
    fun close() {
        cancel()
        scope.cancel()
    }
}
