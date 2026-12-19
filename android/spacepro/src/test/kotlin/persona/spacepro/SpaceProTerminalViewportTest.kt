package persona.spacepro

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.TerminalCellPosition
import persona.core.contracts.api.TerminalScreen
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.spacepro.state.SpatialTerminalCoordinator
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.TerminalPanelRole
import persona.spacepro.state.TerminalSnapshot
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CyclicBarrier
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

class SpaceProTerminalViewportTest {
    private class RecordingTerminal : TerminalTransport {
        override val connection = MutableStateFlow<ConnectionState>(ConnectionState.Online)
        override val features = MutableStateFlow(emptySet<String>())
        override val events = emptyFlow<ServerEvent>()
        val resizes = CopyOnWriteArrayList<TerminalSize>()
        var subscribedSize: TerminalSize? = null

        override fun input(
            key: SessionKey, text: String, size: TerminalSize?, scroll: Int,
            at: TerminalCellPosition?, click: TerminalCellPosition?,
        ): Boolean = resizes.add(requireNotNull(size))

        override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean): Boolean {
            subscribedSize = size
            return true
        }

        override fun unsubscribe(key: SessionKey) = Unit
        override suspend fun screen(key: SessionKey) = TerminalScreen()
    }

    @Test
    fun reportsAndSubscriptionsUseTheBoundedSizeOfTheCurrentPanel() = runTest {
        val key = SessionKey("machine", "terminal")
        val detached = TerminalSize(80, 24)
        val oversized = TerminalSize(Int.MAX_VALUE, Int.MAX_VALUE)
        val bounded = TerminalSize(1000, 1000)
        val lastFrame = TerminalSnapshot(cols = detached.cols, rows = detached.rows, isLive = true)
        val state = MutableStateFlow(SpatialUiState(terminalSnapshots = mapOf(key to lastFrame)))
        val transport = RecordingTerminal()
        val coordinator = SpatialTerminalCoordinator(
            hubStorageLock = Any(), terminalGridsLock = Any(), state = state, defaultScope = backgroundScope,
            currentGenLocked = { 1L }, activeScopeLocked = { backgroundScope }, activeHubScopeLocked = { null },
            activeTerminalTransportLocked = { transport }, isTerminalInUseLocked = { _, _ -> true },
            isTerminalTrackedLocked = { it == key }, markTerminalTrackedLocked = {},
            subscribeTerminalIfStillTracked = { _, _, _ -> true },
        )

        // The last frame still matches Detached while Inspector's larger resize is in flight.
        coordinator.setTerminalViewport(key, TerminalPanelRole.Inspector, oversized)
        coordinator.setTerminalViewport(key, TerminalPanelRole.Detached, detached)
        coordinator.setTerminalViewport(key, TerminalPanelRole.Inspector, oversized)
        assertEquals(listOf(bounded, detached), transport.resizes)
        coordinator.releaseTerminalViewport(key, TerminalPanelRole.Detached)
        assertEquals(bounded, transport.resizes.last())
        assertTrue(coordinator.subscribeAtCurrentSize(transport, key))
        assertEquals(bounded, transport.subscribedSize)

        // Either report can enter first. After both return, the last resize and the next subscription must agree.
        val executor = Executors.newFixedThreadPool(2)
        try {
            repeat(64) { index ->
                val start = CyclicBarrier(2)
                val inspector = TerminalSize(90 + index, 30)
                val reports = listOf(TerminalPanelRole.Inspector to inspector, TerminalPanelRole.Detached to detached)
                val calls = reports.map { (role, size) ->
                    executor.submit {
                        start.await(5, TimeUnit.SECONDS)
                        coordinator.setTerminalViewport(key, role, size)
                    }
                }
                calls.forEach { it.get(5, TimeUnit.SECONDS) }
                assertEquals(detached, transport.resizes.last())
                assertTrue(coordinator.subscribeAtCurrentSize(transport, key))
                assertEquals(detached, transport.subscribedSize)
                coordinator.releaseTerminalViewport(key, TerminalPanelRole.Detached)
                assertEquals(inspector, transport.resizes.last())
            }
        } finally {
            executor.shutdownNow()
        }
    }
}
