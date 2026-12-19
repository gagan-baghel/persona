package persona.android.data

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.PreferenceDataStoreFactory
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.job
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import persona.core.chatlist.ChatReadingKey
import persona.core.chatlist.ChatReadingPosition
import java.io.IOException
import java.io.File

@OptIn(ExperimentalCoroutinesApi::class)
class ScopedChatAnchorsTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun finalWriteRecoversWithoutScrollingAndSurvivesReopening() = runTest {
        val file = File(temp.root, "reading.preferences_pb")
        val diskScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val disk = PreferenceDataStoreFactory.create(scope = diskScope) { file }
        var attempts = 0
        val flaky = object : DataStore<Preferences> by disk {
            override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences {
                if (++attempts == 1) throw IOException("temporary disk error")
                return disk.updateData(transform)
            }
        }
        val key = ChatReadingKey("hub", "conversation")
        val expected = ChatReadingPosition("message", 37, false, setOf("tool"))
        try {
            val anchors = ScopedChatAnchors.open("hub", backgroundScope, flaky)
            anchors.write(key, expected)
            testScheduler.runCurrent()
            assertEquals(1, attempts)
            assertTrue(disk.data.first().asMap().isEmpty())
            testScheduler.advanceTimeBy(60_000)
            testScheduler.runCurrent()
            assertEquals(2, attempts)
            disk.data.first { it[stringPreferencesKey(key.conversation)] != null }
        } finally { diskScope.coroutineContext.job.cancelAndJoin() }

        val reopened = PreferenceDataStoreFactory.create(scope = backgroundScope) { file }
        assertEquals(expected, ScopedChatAnchors.open("hub", backgroundScope, reopened).read(key))
    }

    @Test fun retriesBackOffToABoundedDelayAndStopWithThePairing() = runTest {
        val lifetime = SupervisorJob()
        val scope = CoroutineScope(backgroundScope.coroutineContext + lifetime)
        val attempts = mutableListOf<Long>()
        val anchors = ScopedChatAnchors("hub", scope, emptyMap()) {
            attempts += testScheduler.currentTime
            throw IOException()
        }
        anchors.write(ChatReadingKey("hub", "chat"), ChatReadingPosition())
        testScheduler.advanceTimeBy(180_000)
        lifetime.cancelAndJoin()
        val gaps = attempts.zipWithNext { earlier, later -> later - earlier }
        assertTrue("backoff should increase and reach a cap", gaps.size > 3 && gaps.first() > 0 &&
            gaps[1] > gaps.first() && gaps.last() == gaps[gaps.lastIndex - 1] && gaps.last() <= 30_000)
        val stoppedAt = attempts.size
        testScheduler.advanceTimeBy(180_000)
        assertEquals(stoppedAt, attempts.size)
    }

    @Test fun oldAndNewConversationsAreBoundedInMemoryAndOnDisk() = runTest {
        val file = File(temp.root, "legacy.preferences_pb")
        val disk = PreferenceDataStoreFactory.create(scope = backgroundScope) { file }
        val legacy = (1..300).map { ChatReadingKey("hub", "old-$it") }
        disk.edit { prefs ->
            legacy.forEach { prefs[stringPreferencesKey(it.conversation)] = """{"row":"legacy","offset":7,"end":false}""" }
        }
        val anchors = ScopedChatAnchors.open("hub", backgroundScope, disk)
        assertEquals(128, legacy.count { anchors.read(it) != null })
        disk.data.first { saved -> saved.asMap().keys.count { it.name.startsWith("old-") } == 128 }
        val fresh = (1..300).map { ChatReadingKey("hub", "new-$it") }
        val position = ChatReadingPosition("row", 11, false)
        fresh.forEach { anchors.write(it, position) }
        assertEquals(fresh.takeLast(128), fresh.filter { anchors.read(it) != null })
        disk.data.first { it[stringPreferencesKey(fresh.last().conversation)] != null }
        val reopened = ScopedChatAnchors.open("hub", backgroundScope, disk)
        assertEquals(fresh.takeLast(128), fresh.filter { reopened.read(it) == position })
        assertTrue(legacy.none { reopened.read(it) != null })
        assertEquals(128, disk.data.first().asMap().keys.count { it.name.startsWith("new-") })
        val oldest = fresh.takeLast(128).first()
        reopened.write(oldest, position.copy(offsetPx = 12))
        reopened.write(ChatReadingKey("hub", "one-more"), position)
        disk.data.first { it[stringPreferencesKey("one-more")] != null }
        val again = ScopedChatAnchors.open("hub", backgroundScope, disk)
        assertEquals(12, again.read(oldest)?.offsetPx)
        assertEquals(null, again.read(fresh.takeLast(127).first()))
    }

    @Test fun slowDiskKeepsOnlyTheLatestPositionPerChatAndRecoversFromWriteFailure() = runTest {
        val release = CompletableDeferred<Unit>()
        val batches = mutableListOf<Map<String, ChatReadingPosition>>()
        val anchors = ScopedChatAnchors("hub", backgroundScope, emptyMap()) { batch ->
            batches += batch
            if (batches.size == 1) {
                release.await()
                throw IOException()
            }
        }
        val first = ChatReadingKey("hub", "first")
        val second = ChatReadingKey("hub", "second")
        anchors.write(first, ChatReadingPosition())
        testScheduler.runCurrent()
        repeat(1024) { anchors.write(first, ChatReadingPosition(offsetPx = it)) }
        anchors.write(second, ChatReadingPosition(offsetPx = 5))
        assertEquals(1023, anchors.read(first)?.offsetPx)
        release.complete(Unit)
        testScheduler.advanceTimeBy(30_000)
        testScheduler.runCurrent()
        assertEquals(2, batches.size)
        assertEquals(mapOf("first" to anchors.read(first), "second" to anchors.read(second)), batches.last())
    }
}
