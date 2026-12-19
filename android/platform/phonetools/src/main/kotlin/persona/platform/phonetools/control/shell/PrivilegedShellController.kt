package persona.platform.phonetools.control.shell

import android.content.Context
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/** Lifecycle status of the optional privileged shell channel (built-in wireless ADB or Shizuku). */
enum class PrivilegedShellStatus {
    NotConfigured,
    Pairing,
    Connecting,
    AwaitingAuthorization,
    Running,
    WirelessDebuggingOff,
    Failed,
}

/** Structured error reported by [PrivilegedShellController] without leaking sensitive details. */
enum class PrivilegedShellError {
    None,
    UnsupportedSdk,
    InvalidCode,
    PairingWindowNotFound,
    WrongCode,
    NoWifi,
    AuthorizationRevoked,
    LoopbackAuthTimeout,
    LoopbackAuthDenied,
    KeyUnreadable,
    ConnectFailed,
    HelperStartFailed,
    Unknown,
}

/** Active transport backing the optional uid-2000 privileged shell channel. */
enum class PrivilegedShellBackend(val wireName: String) {
    None("none"),
    BuiltinWirelessAdb("builtin_wireless_adb"),
    BuiltinLoopbackTcpAdb("builtin_loopback_tcp_adb"),
    Shizuku("shizuku"),
    ;

    companion object {
        fun fromWireNameOrDefault(
            raw: String?,
            fallback: PrivilegedShellBackend = BuiltinWirelessAdb,
        ): PrivilegedShellBackend = entries.firstOrNull { it.wireName == raw } ?: fallback
    }
}

/** Verified identity and capabilities reported by an attached uid-2000 shell channel. */
data class PrivilegedShellIdentity(
    val uid: Int,
    val pid: Int,
    val backend: String,
    val capabilities: Set<String> = emptySet(),
)

/** Observable capability and connection state of the optional privileged shell layer. */
data class PrivilegedShellUiState(
    val active: Boolean = false,
    val status: PrivilegedShellStatus = PrivilegedShellStatus.NotConfigured,
    val backend: String = PrivilegedShellBackend.None.wireName,
    val wirelessPaired: Boolean = false,
    val loopbackTcpAuthorized: Boolean = false,
    val loopbackTcpPort: Int? = null,
    val wirelessDebuggingEnabled: Boolean? = null,
    val pairingDiscoveryActive: Boolean = false,
    val discoveredPairingPort: Int? = null,
    val scanningPorts: Boolean = false,
    val shizukuInstalled: Boolean = false,
    val shizukuRunning: Boolean = false,
    val shizukuPermissionGranted: Boolean = false,
    val capabilities: Set<String> = emptySet(),
    val error: PrivilegedShellError = PrivilegedShellError.None,
) {
    val isReady: Boolean
        get() = active && status == PrivilegedShellStatus.Running && backend != PrivilegedShellBackend.None.wireName

    val hasConfiguredBackend: Boolean
        get() = wirelessPaired || loopbackTcpAuthorized || (shizukuRunning && shizukuPermissionGranted)
}

/**
 * Optional privileged shell abstraction for remote phone control.
 *
 * Implementations MUST stay completely dormant (no system observers, mDNS discovery, Shizuku
 * listeners, sockets, or helper processes) until [setActive] is called with `true`.
 */
interface PrivilegedShellController {
    val state: StateFlow<PrivilegedShellUiState>
    val isActive: Boolean
    val isReady: Boolean
    val isWirelessPaired: Boolean
    val isLoopbackTcpAuthorized: Boolean

    fun setActive(active: Boolean)
    fun refreshStatus()
    fun startPairingDiscovery()
    fun stopDiscovery()
    suspend fun pairWithCode(rawCode: String, manualPort: Int? = null): Boolean
    suspend fun connectNow(portOverride: Int? = null)
    suspend fun unpair()
    suspend fun probeIdentity(): PrivilegedShellIdentity?
    fun requestShizukuOrOpen(context: Context): Boolean
    fun openWirelessDebuggingSettings(context: Context): Boolean
    fun activeShell(): IPhoneControlShell? = null
    fun releaseAllDisplays() = Unit

    /** Dormant no-op implementation used when no privileged shell bridge is wired (e.g. unit tests). */
    object NoOp : PrivilegedShellController {
        private val _state = MutableStateFlow(PrivilegedShellUiState())
        override val state: StateFlow<PrivilegedShellUiState> = _state.asStateFlow()
        override val isActive: Boolean = false
        override val isReady: Boolean = false
        override val isWirelessPaired: Boolean = false
        override val isLoopbackTcpAuthorized: Boolean = false

        override fun setActive(active: Boolean) = Unit
        override fun refreshStatus() = Unit
        override fun startPairingDiscovery() = Unit
        override fun stopDiscovery() = Unit
        override suspend fun pairWithCode(rawCode: String, manualPort: Int?): Boolean = false
        override suspend fun connectNow(portOverride: Int?) = Unit
        override suspend fun unpair() = Unit
        override suspend fun probeIdentity(): PrivilegedShellIdentity? = null
        override fun requestShizukuOrOpen(context: Context): Boolean = false
        override fun openWirelessDebuggingSettings(context: Context): Boolean = false
        override fun activeShell(): IPhoneControlShell? = null
        override fun releaseAllDisplays() = Unit
    }
}
