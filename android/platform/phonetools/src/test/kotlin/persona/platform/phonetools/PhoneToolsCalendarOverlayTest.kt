package persona.platform.phonetools

import android.Manifest
import android.app.Application
import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows
import org.robolectric.annotation.Config
import persona.core.contracts.HubScope
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.PhoneToolCall
import persona.core.contracts.api.PhoneToolResult
import persona.core.contracts.api.PhoneToolSpec
import persona.core.contracts.api.PhoneToolsTransport
import persona.core.contracts.api.SocketHello
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.lang.reflect.Proxy

/** Verifies the opt-in To-dos calendar device events switch in Settings › Phone data (#19237 Part 2). */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "zh-w400dp-h1200dp-xhdpi")
class PhoneToolsCalendarOverlayTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    @Before fun clearPrefs() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        app.getSharedPreferences("todos_calendar", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @After fun tearDown() {
        scope.cancel()
    }

    @Test fun calendarOverlaySwitchPersistsIndependentlyOfPhoneToolSettings() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        Shadows.shadowOf(app).grantPermissions(Manifest.permission.READ_CALENDAR)
        val connection = Proxy.newProxyInstance(HubConnection::class.java.classLoader, arrayOf(HubConnection::class.java)) { _, method, _ ->
            when (method.name) {
                "getState" -> MutableStateFlow(ConnectionState.WaitingForNetwork)
                "getCurrentHello" -> MutableStateFlow<SocketHello?>(null)
                "getEvents" -> emptyFlow<Any>()
                else -> error("unused: ${method.name}")
            }
        } as HubConnection
        val transport = object : PhoneToolsTransport {
            override val calls = emptyFlow<PhoneToolCall>()
            override fun discardPending() = Unit
            override fun register(deviceId: String, deviceName: String, simulator: Boolean, tools: List<PhoneToolSpec>) = true
            override fun result(callId: String, result: PhoneToolResult) = true
        }
        val runtime = PhoneToolsRuntime(app, HubScope("hub-cal-test", "one"), "device", connection, transport, scope)
        runBlocking { runtime.settings.setEnabled(PhoneSource.Calendar, false) }
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                PhoneToolsScreen(runtime, navigator)
            }
        }
        rule.waitForIdle()
        val prefs = app.getSharedPreferences("todos_calendar", Context.MODE_PRIVATE)
        assertFalse(prefs.getBoolean("show_device_events", false))

        rule.onNode(hasScrollAction()).performScrollToNode(hasTestTag("phone-tools-todo-calendar-events"))
        rule.onNodeWithTag("phone-tools-todo-calendar-events").performClick()
        rule.waitForIdle()

        assertTrue(prefs.getBoolean("show_device_events", false))
        // Does not turn on AI hub Calendar phone tool.
        assertFalse(PhoneSource.Calendar in runtime.settings.enabled.value)

        // Toggle back off.
        rule.onNodeWithTag("phone-tools-todo-calendar-events").performClick()
        rule.waitForIdle()
        assertFalse(prefs.getBoolean("show_device_events", false))
    }
}
