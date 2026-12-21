package persona.platform.notify

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.NotifyEvent
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.SessionsRepository
import java.io.IOException

/**
 * #28878: an assistant reminder a hub sent without a `delivery_id` (no per-device replay) is never sent again, so a
 * preferences lookup that is not ready or fails for a moment must not lose it, and one lost notice must not stop the
 * resident service from delivering the next ones. Preferences go null at every reconnect while the route is picked
 * again (`PreferencesReconnectTest`), and a lookup whose route was replaced meanwhile ends in "Pairing changed".
 */
class ReminderDeliveryTest {
    private val reminder = NotifyEvent("assistant", "machine", "conversation", title = "Reminder", body = "Ready")
    private val sessionList = MutableStateFlow<List<Session>>(emptyList())
    private val sessions = object : SessionsRepository {
        override val machines = MutableStateFlow<List<Machine>>(emptyList())
        override val sessions = sessionList
        override suspend fun refresh() = Unit
    }
    private val interactions = object : InteractionCenter {
        override val pending = MutableStateFlow<List<Interaction>>(emptyList())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    private fun delivery(
        posted: MutableList<NotifyEvent>,
        suppressed: (SessionKey) -> Boolean = { false },
        preferences: suspend () -> DeviceNotificationPreferences?,
    ) = NotificationDelivery(interactions, sessions, suppressed, { _, _, _ -> fail("Not a request") },
        { posted += it }, {}, preferences, postWithPreferences = { event, _ -> posted += event })

    @Test fun preferencesNotReadyAtAReconnectKeepTheReminder() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        delivery(posted) { if (++reads == 1) null else DeviceNotificationPreferences() }.accept(reminder)
        assertEquals(2, reads)
        assertEquals(listOf(reminder), posted)
    }

    @Test fun aLookupThatFailsForAMomentKeepsTheReminder() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        delivery(posted) {
            if (++reads == 1) throw IOException("Temporary disconnect")
            DeviceNotificationPreferences()
        }.accept(reminder)
        assertEquals(2, reads)
        assertEquals(listOf(reminder), posted)
    }

    @Test fun aLookupThatTimesOutKeepsTheReminder() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        delivery(posted) {
            if (++reads == 1) delay(8_001)
            DeviceNotificationPreferences()
        }.accept(reminder)
        assertEquals(2, reads)
        assertEquals(listOf(reminder), posted)
    }

    @Test fun aRouteReplacedUnderTheLookupKeepsTheReminder() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        delivery(posted) {
            // WiredDeviceSettings: the route the lookup started on is gone, so its answer is not used.
            if (++reads == 1) throw CancellationException("Pairing changed")
            DeviceNotificationPreferences()
        }.accept(reminder)
        assertEquals(2, reads)
        assertEquals(listOf(reminder), posted)
    }

    @Test fun preferencesThatNeverBecomeReadyStopAfterThreeAttempts() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        delivery(posted) { reads++; null }.accept(reminder)
        assertEquals(3, reads)
        assertTrue(posted.isEmpty())
        assertEquals(750L, testScheduler.currentTime)
    }

    @Test fun theDeliverysOwnCancellationIsNeverRetried() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        val looking = CompletableDeferred<Unit>()
        val job = launch {
            delivery(posted) { reads++; looking.complete(Unit); awaitCancellation() }.accept(reminder)
        }
        looking.await()
        job.cancelAndJoin()
        testScheduler.advanceUntilIdle()
        assertTrue(job.isCancelled)
        assertEquals(1, reads)
        assertTrue(posted.isEmpty())
    }

    @Test fun theCheckedPreferencesBuildTheNotification() = runTest {
        val settings = DeviceNotificationPreferences(input = false, lockDetails = true)
        val posted = mutableListOf<Pair<NotifyEvent, DeviceNotificationPreferences>>()
        NotificationDelivery(interactions, sessions, { false }, { _, _, _ -> fail("Not a request") },
            { fail("A reminder is built with the preferences delivery checked, not the binding read again") }, {},
            preferences = { settings }, postWithPreferences = { event, preferences -> posted += event to preferences })
            .accept(reminder)
        assertEquals(listOf(reminder to settings), posted)
    }

    @Test fun aVisibleConversationAndAQuietTaskStillHoldTheReminderBack() = runTest {
        var reads = 0
        val posted = mutableListOf<NotifyEvent>()
        val conversation = SessionKey("machine", "conversation")
        delivery(posted, suppressed = { it == conversation }) { reads++; DeviceNotificationPreferences() }.accept(reminder)
        sessionList.value = listOf(Session(machineId = "machine", sessionId = "conversation", quiet = true))
        delivery(posted) { reads++; DeviceNotificationPreferences() }.accept(reminder)
        assertTrue(posted.isEmpty())
        assertEquals(0, reads)
    }

    @Test fun aReminderGivenUpOnDoesNotStopTheNextOne() = runTest {
        val first = reminder.copy(sessionId = "first", body = "First")
        val second = reminder.copy(sessionId = "second", body = "Second")
        var lookups = 0
        val posted = mutableListOf<NotifyEvent>()
        val failures = mutableListOf<Exception>()
        // The route keeps changing under each of the first reminder's lookups; it has settled when the second comes.
        val delivery = delivery(posted) {
            if (lookups++ < 3) throw CancellationException("Pairing changed")
            DeviceNotificationPreferences()
        }
        val outcome = runCatching { flowOf<ServerEvent>(first, second).deliverTo(delivery) { failures += it } }
        assertTrue("the delivery loop ended: $outcome", outcome.isSuccess)
        assertEquals(listOf(second), posted)
        assertEquals(1, failures.size)
    }
}
