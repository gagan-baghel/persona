package persona.android.di

import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.InboxEventFields
import persona.core.contracts.InboxFolderBy
import persona.core.contracts.InboxHandling
import persona.core.domain.inbox.InboxItem
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxSnapshot

class InboxFoldersGroupTranslationTest {
    @Test fun groupTranslationPreservesFolderAndFolderByWhileNamespacingMachines() {
        val names = GroupNames("work-hub")
        val record = InboxRecord(
            item = InboxItem(
                id = "lark:1",
                title = "Build alert",
                folder = "work/alerts/engine",
                folderBy = InboxFolderBy.USER,
            ),
            event = InboxEventFields(
                handling = InboxHandling(owner = "manager", state = "agent", machineId = "mac-1", sessionId = "s-1"),
                folder = "work/alerts/engine",
                folderBy = InboxFolderBy.USER,
            ),
        )

        val translated = InboxSnapshot(records = listOf(record)).inGroup(names).records.single()
        assertEquals("work/alerts/engine", translated.item.folder)
        assertEquals(InboxFolderBy.USER, translated.item.folderBy)
        assertEquals("work/alerts/engine", translated.event.folder)
        assertEquals(InboxFolderBy.USER, translated.event.folderBy)
        assertEquals("mac-1~work-hub", translated.event.handling?.machineId)
    }
}
