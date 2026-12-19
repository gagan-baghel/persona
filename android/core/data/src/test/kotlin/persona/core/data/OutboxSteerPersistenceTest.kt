package persona.core.data

import android.database.sqlite.SQLiteDatabase
import androidx.room.Room
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import persona.core.contracts.HubScope
import persona.core.contracts.SessionKey
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import java.io.File

/** Explicit follow-up steer choices survive a database reopen and fresh sender, and version 8 rows migrate with null. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class OutboxSteerPersistenceTest {
    @get:Rule val folder = TemporaryFolder()
    private val scope = HubScope("hub", "steer-persistence-test")
    private var database: PersistentDatabase? = null

    @After fun close() {
        database?.close()
        database = null
    }

    private fun open(file: File): PersistentDatabase = Room.databaseBuilder(
        RuntimeEnvironment.getApplication(), PersistentDatabase::class.java, file.absolutePath,
    ).allowMainThreadQueries().build().also { database = it }

    private class RecordingTransport(ready: Boolean) : MessageTransport {
        override val readyToSend = MutableStateFlow(ready)
        override val supportsClientOps = false
        val requests = MutableStateFlow<List<MessageRequest>>(emptyList())
        override suspend fun send(request: MessageRequest): MessageTransportResult {
            requests.value = requests.value + request
            return MessageTransportResult.Accepted
        }
    }

    @Test fun steerChoiceSurvivesReopenAndResendFromFreshSender() = runBlocking {
        val file = folder.newFile("outbox-steer.db")
        val session = SessionKey("machine", "codex-session")

        // Process 1: queue three messages while offline (explicit Queue, explicit Steer, omitted).
        var db = open(file)
        val firstScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val offline = RecordingTransport(ready = false)
        val firstSender = OutboxMessageSender(scope, RoomOutboxStore(db, scope), offline, firstScope)
        try {
            firstSender.send(session, "keep queued", "m-queue", null, null, null, null, emptyList(), steer = false)
            firstSender.send(session, "steer now", "m-steer", null, null, null, null, emptyList(), steer = true)
            firstSender.send(session, "idle send", "m-null", null, null, null, null, emptyList(), steer = null)
            withTimeout(5_000) { RoomOutboxStore(db, scope).entries.first { it.size == 3 } }
        } finally {
            firstSender.close()
            firstScope.cancel()
        }
        db.close()
        database = null

        // Process 2: reopen the database and drain with a fresh OutboxMessageSender once online.
        db = open(file)
        val store = RoomOutboxStore(db, scope)
        val restored = store.entries.first().associateBy { it.clientMessageId }
        assertEquals(false, restored.getValue("m-queue").steer)
        assertEquals(true, restored.getValue("m-steer").steer)
        assertNull(restored.getValue("m-null").steer)

        val secondScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        val online = RecordingTransport(ready = true)
        val secondSender = OutboxMessageSender(scope, store, online, secondScope)
        try {
            val sent = withTimeout(5_000) { online.requests.first { it.size == 3 } }
            assertEquals(false, sent[0].steer)
            assertEquals("m-queue", sent[0].clientMessageId)
            assertEquals(true, sent[1].steer)
            assertEquals("m-steer", sent[1].clientMessageId)
            assertNull(sent[2].steer)
            assertEquals("m-null", sent[2].clientMessageId)
        } finally {
            secondSender.close()
            secondScope.cancel()
        }
    }

    @Test fun versionEightRowsMigrateWithNullSteer() = runBlocking {
        val file = folder.newFile("migration-v8.db")
        val sqlite = SQLiteDatabase.openOrCreateDatabase(file, null)
        try {
            sqlite.execSQL("CREATE TABLE IF NOT EXISTS outbox (position INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, scope TEXT NOT NULL, machine TEXT NOT NULL, session TEXT NOT NULL, client_msg_id TEXT NOT NULL, text TEXT NOT NULL, clear_draft TEXT, state TEXT NOT NULL, error TEXT, created_at INTEGER NOT NULL, main_target INTEGER NOT NULL DEFAULT 0, op_id TEXT, launcher TEXT, model TEXT, apply_switch INTEGER NOT NULL DEFAULT 0, via TEXT, reason TEXT)")
            sqlite.execSQL("CREATE UNIQUE INDEX IF NOT EXISTS index_outbox_scope_client_msg_id ON outbox (scope, client_msg_id)")
            sqlite.execSQL("CREATE TABLE IF NOT EXISTS drafts (scope TEXT NOT NULL, machine TEXT NOT NULL, session TEXT NOT NULL, text TEXT NOT NULL, version INTEGER NOT NULL, attachments TEXT NOT NULL DEFAULT '[]', session_version TEXT, PRIMARY KEY(scope, machine, session))")
            sqlite.execSQL("CREATE TABLE IF NOT EXISTS main_conversation (scope TEXT NOT NULL, machine TEXT, session TEXT, PRIMARY KEY(scope))")
            sqlite.execSQL("CREATE TABLE IF NOT EXISTS room_master_table (id INTEGER PRIMARY KEY, identity_hash TEXT)")
            sqlite.execSQL("INSERT INTO room_master_table (id, identity_hash) VALUES (42, 'aa9709962acd63cd627da9722bc92dc0')")
            sqlite.execSQL("INSERT INTO outbox (scope, machine, session, client_msg_id, text, state, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
                arrayOf<Any>(scope.path, "machine", "session", "old-v8", "typed", "queued", 1))
            sqlite.version = 8
        } finally {
            sqlite.close()
        }
        val db = open(file)
        assertEquals(9, db.openHelper.readableDatabase.version)
        val restored = RoomOutboxStore(db, scope).entries.first().single()
        assertEquals("old-v8", restored.clientMessageId)
        assertNull(restored.steer)
    }
}
