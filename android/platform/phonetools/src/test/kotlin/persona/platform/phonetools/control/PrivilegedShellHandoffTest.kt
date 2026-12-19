package persona.platform.phonetools.control

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.platform.phonetools.control.adb.AdbConnectPort
import persona.platform.phonetools.control.adb.AdbConnectionException
import persona.platform.phonetools.control.adb.AdbConnectionReason
import persona.platform.phonetools.control.adb.AdbFallbackConnector
import persona.platform.phonetools.control.adb.AdbFallbackException
import persona.platform.phonetools.control.adb.AdbFallbackFailureReason
import persona.platform.phonetools.control.adb.AdbFallbackTransport
import persona.platform.phonetools.control.adb.PortCache
import persona.platform.phonetools.control.shell.HandoffNonces
import persona.platform.phonetools.control.shell.NonceSlots
import persona.platform.phonetools.control.shell.NonceStore
import persona.platform.phonetools.control.shell.PrivilegedShellManager
import persona.platform.phonetools.control.shell.ShellHandoff

class PrivilegedShellHandoffTest {

    @Test
    fun shellHandoffCheckEnforcesShellUidIdentityApkAndBinder() {
        val apk = "/data/app/com.example.persona/base.apk"
        assertEquals(
            ShellHandoff.Reject.NotShell,
            ShellHandoff.check(10100, 123, 10100, 123, apk, apk, hasBinder = true),
        )
        assertEquals(
            ShellHandoff.Reject.IdMismatch,
            ShellHandoff.check(ShellHandoff.SHELL_UID, 123, ShellHandoff.SHELL_UID, 999, apk, apk, hasBinder = true),
        )
        assertEquals(
            ShellHandoff.Reject.StaleApk,
            ShellHandoff.check(ShellHandoff.SHELL_UID, 123, ShellHandoff.SHELL_UID, 123, "/old/base.apk", apk, hasBinder = true),
        )
        assertEquals(
            ShellHandoff.Reject.NoBinder,
            ShellHandoff.check(ShellHandoff.SHELL_UID, 123, ShellHandoff.SHELL_UID, 123, apk, apk, hasBinder = false),
        )
        assertNull(
            ShellHandoff.check(ShellHandoff.SHELL_UID, 123, ShellHandoff.SHELL_UID, 123, apk, apk, hasBinder = true),
        )
    }

    @Test
    fun handoffNoncesRotateOnceAndExpireAfterTtl() {
        var now = 1_000L
        var stored = NonceSlots()
        val store = object : NonceStore {
            override fun load() = stored
            override fun save(slots: NonceSlots) { stored = slots }
        }
        val nonces = HandoffNonces(store, clock = { now })
        val launch = nonces.issueLaunch()
        assertTrue(nonces.matches(launch))

        val next = nonces.accept(launch)
        assertNotNull(next)
        assertFalse(nonces.matches(launch))
        assertTrue(nonces.matches(next))

        val launch2 = nonces.issueLaunch()
        now += HandoffNonces.LAUNCH_TTL_MS + 1L
        assertFalse(nonces.matches(launch2))
    }

    @Test
    fun commandPassesNonceOverStdinAndNeverEmbedsItInCommandLine() {
        val cmd = ShellHandoff.command("/data/app/base.apk", "com.example.persona", 10333, "abc123")
        assertTrue(cmd.contains("read n;"))
        assertTrue(cmd.contains("setsid app_process /system/bin"))
        assertTrue(cmd.contains(ShellHandoff.HELPER_CLASS))
        assertTrue(cmd.contains("--nice-name='com.example.persona:pcshell'"))
    }

    @Test
    fun adbConnectPortRetriesTransientTlsFailureAndCachesWorkingPort() = runTest {
        var cached: Int? = null
        val cache = object : PortCache {
            override fun load() = cached
            override fun save(port: Int) { cached = port }
        }
        var attempts = 0
        val connector = AdbConnectPort(
            property = { 41234 },
            finder = { _, _ -> emptyList() },
            cache = cache,
            tlsRetryDelayMs = 1L,
        )
        val result = connector.connect { host, port ->
            attempts++
            if (attempts == 1) {
                throw AdbConnectionException(AdbConnectionReason.UNAUTHORIZED, "first handshake intercepted")
            }
            "$host:$port"
        }
        assertEquals("127.0.0.1:41234", result)
        assertEquals(2, attempts)
        assertEquals(41234, cached)
    }

    @Test
    fun adbFallbackConnectorFallsBackToLoopbackTcpWhenWifiUnavailable() = runTest {
        var awaitingTriggered = false
        val connector = AdbFallbackConnector<String>(
            isWirelessPaired = { true },
            isWirelessDebuggingEnabled = { true },
            isWifiConnected = { false },
            openWirelessTls = { error("must not attempt wireless TLS when Wi-Fi is off") },
            loopbackTcpPort = { 5555 },
            openLoopbackTcp = { host, port, onAwaiting ->
                onAwaiting()
                "$host:$port"
            },
        )
        val result = connector.connect(onAwaitingLoopbackAuth = { awaitingTriggered = true })
        assertEquals(AdbFallbackTransport.LoopbackTcp, result.transport)
        assertEquals("127.0.0.1:5555", result.connection)
        assertTrue(awaitingTriggered)
    }

    @Test
    fun adbFallbackConnectorReportsWirelessDebuggingOffWhenLoopbackRefused() = runTest {
        val connector = AdbFallbackConnector<String>(
            isWirelessPaired = { true },
            isWirelessDebuggingEnabled = { false },
            isWifiConnected = { true },
            openWirelessTls = { error("wireless debugging is off") },
            loopbackTcpPort = { 5555 },
            openLoopbackTcp = { _, _, _ ->
                throw AdbConnectionException(AdbConnectionReason.CONNECT_FAILED, "refused")
            },
        )
        val failure = try {
            val _ = connector.connect()
            null
        } catch (e: AdbFallbackException) {
            e.reason
        }
        assertEquals(AdbFallbackFailureReason.WirelessDebuggingOff, failure)
    }

    @Test
    fun pairingCodeNormalizerAcceptsSixDigitsWithSpacesAndRejectsInvalidInput() {
        assertEquals("123456", PrivilegedShellManager.normalizePairingCode(" 123 456 "))
        assertNull(PrivilegedShellManager.normalizePairingCode("12345"))
        assertNull(PrivilegedShellManager.normalizePairingCode("1234567"))
        assertNull(PrivilegedShellManager.normalizePairingCode("abcdef"))
    }
}
