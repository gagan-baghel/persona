package persona.core.data

import androidx.room.Room
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import persona.core.contracts.HubScope
import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.DraftAttachment
import persona.core.contracts.api.DraftAttachmentType
import persona.core.contracts.api.DraftKey
import persona.core.contracts.generated.GroupID
import persona.core.contracts.api.DraftSessionVersion

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class DraftStoreTest {
    @Test fun collaborationDraftsBelongToTheirPairingManagerAndGroup() = runTest {
        val db = Room.inMemoryDatabaseBuilder(RuntimeEnvironment.getApplication(), PersistentDatabase::class.java).build()
        try {
            val origin = HubScope("hub", "first")
            val other = HubScope("hub", "second")
            val one = DraftStore(db, origin)
            val two = DraftStore(db, other)
            val key = DraftKey.Collab(origin, origin, "assistant", GroupID("group"))
            val saved = one.save(key, "pending message", 0)
            assertEquals(saved, one.read(key))
            assertEquals("", two.read(key).text)
            assertEquals("", one.read(key.copy(manager = "other")).text)
            assertEquals("", one.read(key.copy(group = null)).text)
            assertEquals("", one.read(DraftKey.InboxReply("group")).text)
            assertEquals("", one.read(key.copy(group = GroupID("different"))).text)

            // Group ids are manager-local. Preserve the original draft when meshes merge, but never open it
            // as the other manager's same-numbered group, even if that destination has no draft yet.
            val dao = db.records()
            val unsent = unsentOf(emptyList(), dao.drafts(origin.path), sourceScope = origin.path)
            val (_, moved) = adopted(unsent, other.path, emptySet())
            dao.putDraft(moved.single())
            assertEquals("", one.read(key.copy(origin = other)).text)
            val local = key.copy(origin = other, storage = other)
            assertEquals("", two.read(local).text)
            two.save(local, "different group", 0)
            assertEquals("pending message", two.read(key).text)
            assertEquals("different group", two.read(local).text)
        } finally {
            db.close()
        }
    }

    @Test fun savedPromptProvenanceRoundTripsAlongsideLegacyDraftMetadata() = runTest {
        val scope = HubScope("hub", "draft-test")
        val session = SessionKey("machine", "session")
        val key = DraftKey.Chat(session)
        val attachment = DraftAttachment("file", DraftAttachmentType.File, "content://file", "example.txt")
        val database = Room.inMemoryDatabaseBuilder(RuntimeEnvironment.getApplication(), PersistentDatabase::class.java).build()
        try {
            database.records().putDraft(DraftRow(scope.path, session.machineId, session.sessionId, "/clear", 1,
                attachments = """[{"id":"file","type":"File","uri":"content://file","name":"example.txt"}]""",
                session_version = """{"history":"history","instance":"pane"}"""))
            val store = DraftStore(database, scope)
            val old = store.read(key)
            assertFalse(old.hasPickedSavedPrompt)
            assertEquals(listOf(attachment), old.attachments)
            assertEquals(DraftSessionVersion("history", "pane"), old.sessionVersion)

            var revision = old.version
            for (version in listOf(old.sessionVersion, DraftSessionVersion(), null)) {
                val saved = store.save(key, old.text, revision, old.attachments, version, hasPickedSavedPrompt = true)
                assertEquals(old.copy(version = revision + 1, sessionVersion = version, hasPickedSavedPrompt = true), saved)
                assertEquals(saved, DraftStore(database, scope).read(key))
                if (version != null) {
                    val row = requireNotNull(database.records().draft(scope.path, session.machineId, session.sessionId))
                    assertEquals(version, JsonCodec.decodeFromString<DraftSessionVersion>(requireNotNull(row.session_version)))
                }
                revision = saved.version
            }

            val manual = store.save(key, old.text, revision)
            assertFalse(manual.hasPickedSavedPrompt)
            assertEquals(manual, DraftStore(database, scope).read(key))

            val photo = DraftAttachment("photo", DraftAttachmentType.Image, "content://photo", "shot.jpg",
                size = 54321L, scaledBytes = 12345L)
            val withPhoto = store.save(key, "see photo", manual.version, listOf(photo), null, hasPickedSavedPrompt = false)
            assertEquals(listOf(photo), DraftStore(database, scope).read(key).attachments)
            assertEquals(12345L, withPhoto.attachments.single().scaledBytes)
        } finally {
            database.close()
        }
    }
}
