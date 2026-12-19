package persona.feature.terminal

import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.TerminalCellPosition
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.terminal.TerminalGrid

@OptIn(ExperimentalCoroutinesApi::class)
class TerminalViewModelNativeTest {
    private val key = SessionKey("machine", "session")

    @Test fun takeoverReleaseResizeResumeAndClearOwnNativeHandles() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val store = ViewModelStore()
        val engines = NativeEngines()
        try {
            val fake = FakeTerminal()
            val requestedSizes = mutableListOf<TerminalSize>()
            val transport = object : TerminalTransport by fake {
                override fun input(
                    key: SessionKey, text: String, size: TerminalSize?, scroll: Int,
                    at: TerminalCellPosition?, click: TerminalCellPosition?,
                ): Boolean {
                    if (size != null) requestedSizes += size
                    return fake.input(key, text, size, scroll, at, click)
                }
            }
            val preferences = MemoryTerminalPreferences(drive = false, nativeVtEnabled = true)
            val frames = TerminalFrames(nativeEnabled = { preferences.nativeVtEnabled }, createNative = engines::create)
            val model = store.own(TerminalViewModel(key, transport, dispatcher, preferences, frames = frames))
            val phone = TerminalSize(20, 6)
            model.grid(phone)
            val running = launch { model.run() }
            runCurrent()
            try {
                assertNull(fake.subscriptions.single().size)
                fake.events.emit(terminalFrame(1, true, "mirror")); runCurrent()
                assertEquals("mirror", TerminalGrid.plain(model.state.value.lines[0]))
                val watching = engines.created.single()

                model.takeOver(force = true)
                watching.assertClosed()
                assertEquals(FakeTerminal.Subscription(null, 0, phone, true), fake.subscriptions.last())
                assertEquals(TerminalControl.Starting, model.state.value.control)
                fake.events.emit(TerminalControlEvent(key.machineId, key.sessionId, "active")); runCurrent()
                fake.events.emit(terminalFrame(1, true, "takeover", "controlled", phone.cols, phone.rows)); runCurrent()
                assertEquals(TerminalControl.Active, model.state.value.control)
                val driving = engines.created.last()
                assertEquals(2, engines.created.size)
                assertEquals(phone.rows, model.state.value.rows)

                val short = TerminalSize(20, 4)
                model.grid(short)
                advanceTimeBy(250); runCurrent()
                assertEquals(listOf(short), requestedSizes)
                fake.events.emit(terminalFrame(2, true, "resized", "controlled", short.cols, short.rows)); runCurrent()
                assertEquals(short.rows, model.state.value.rows)
                assertEquals("resized", TerminalGrid.plain(model.state.value.lines[0]))
                assertEquals(2, engines.created.size)
                assertEquals(0, driving.closeCalls)

                fake.connection.value = ConnectionState.Connecting
                advanceTimeBy(250); runCurrent()
                fake.connection.value = ConnectionState.Online
                advanceTimeBy(250); runCurrent()
                assertEquals(FakeTerminal.Subscription("controlled", 2, short, false), fake.subscriptions.last())
                fake.events.emit(TerminalControlEvent(key.machineId, key.sessionId, "active")); runCurrent()
                fake.events.emit(terminalFrame(3, false, "-diff", "controlled", short.cols, short.rows)); runCurrent()
                assertEquals("resized-diff", TerminalGrid.plain(model.state.value.lines[0]))
                assertEquals(0, driving.closeCalls)

                model.watch()
                driving.assertClosed()
                assertEquals(FakeTerminal.Subscription(null, 0, null, false), fake.subscriptions.last())
                assertEquals(TerminalControl.Watching, model.state.value.control)
                fake.events.emit(terminalFrame(1, true, "released", "released")); runCurrent()
                assertEquals("released", TerminalGrid.plain(model.state.value.lines[0]))
                assertEquals(3, engines.created.size)
                val released = engines.created.last()
                assertEquals(0, released.closeCalls)

                store.clear()
                released.assertClosed()
            } finally {
                running.cancelAndJoin()
            }
            assertEquals(1, fake.unsubscribes)
            engines.created.forEach(TrackedNative::assertClosed)
        } finally {
            store.clear()
            Dispatchers.resetMain()
        }
    }

    @Test fun productionModelAppliesDeviceChoiceAtTheNextFullFrameOrReopening() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val store = ViewModelStore()
        try {
            val transport = FakeTerminal()
            val preferences = MemoryTerminalPreferences(drive = false)
            val model = store.own(TerminalViewModel(key, transport, dispatcher, preferences))
            val running = launch { model.run() }
            runCurrent()
            try {
                transport.events.emit(terminalFrame(1, true, "primary")); runCurrent()
                preferences.nativeVtEnabled = true
                transport.events.emit(terminalFrame(2, false, "\u001b[?1049h\u001b[HX")); runCurrent()
                assertEquals("Xrimary", TerminalGrid.plain(model.state.value.lines[0]))
                transport.events.emit(terminalFrame(3, true, "primary\u001b[?1049h\u001b[HX")); runCurrent()
                assertEquals("X", TerminalGrid.plain(model.state.value.lines[0]))

                preferences.nativeVtEnabled = false
                transport.events.emit(terminalFrame(4, false, "\u001b[HY")); runCurrent()
                assertEquals("Y", TerminalGrid.plain(model.state.value.lines[0]))
                transport.events.emit(terminalFrame(5, true, "legacy\u001b[?1049h\u001b[HX")); runCurrent()
                assertEquals("Xegacy", TerminalGrid.plain(model.state.value.lines[0]))
            } finally {
                running.cancelAndJoin()
            }

            preferences.nativeVtEnabled = true
            val reopened = launch { model.run() }
            runCurrent()
            try {
                assertEquals(FakeTerminal.Subscription(null, 0, null, false), transport.subscriptions.last())
                transport.events.emit(terminalFrame(1, true, "reopened\u001b[?1049h\u001b[HX")); runCurrent()
                assertEquals("X", TerminalGrid.plain(model.state.value.lines[0]))
            } finally {
                reopened.cancelAndJoin()
            }
        } finally {
            store.clear()
            Dispatchers.resetMain()
        }
    }

    private fun ViewModelStore.own(model: TerminalViewModel) = ViewModelProvider(this, object : ViewModelProvider.Factory {
        @Suppress("UNCHECKED_CAST")
        override fun <T : ViewModel> create(modelClass: Class<T>): T = model as T
    })[TerminalViewModel::class.java]
}
