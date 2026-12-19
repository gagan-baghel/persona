package persona.feature.chat

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot

class CollaborationRoleScopeTest {
    private val main = SessionKey("computer", "main")
    private val conversation = Session("computer", "assistant-chat")
    private val agent = SessionKey("computer", "agent-chat")
    private val snapshot = AssistantSnapshot(
        mainSession = main, conversations = listOf(conversation), managerId = "work", collaborationRoles = true,
    )

    @Test fun aColdLinkCannotBorrowTheSelectedAssistantsRoles() {
        assertFalse(snapshot.collaborationRolesForChat(agent, null, null, "work"))
        assertFalse(snapshot.collaborationRolesForChat(agent, " ", null, "work"))
        assertFalse(snapshot.collaborationRolesForChat(agent, "personal", null, "work"))
        assertFalse(snapshot.collaborationRolesForChat(agent, null, "personal", "work"))
        assertFalse(snapshot.collaborationRolesForChat(agent, "work", "personal", "work"))
        assertFalse(snapshot.collaborationRolesForChat(agent, "work", "work", "personal"))
    }

    @Test fun theSelectedAssistantsOwnChatsUseItsRolesOnceOwnershipIsKnown() {
        assertTrue(snapshot.collaborationRolesForChat(agent, "work", null, "work"))
        assertTrue(snapshot.collaborationRolesForChat(agent, null, "work", "work"))
        assertTrue(snapshot.collaborationRolesForChat(main, null, null, "work"))
        assertTrue(snapshot.collaborationRolesForChat(conversation.key, null, null, "work"))
        assertFalse(snapshot.collaborationRolesForChat(main, null, "personal", "work"))
        for (setting in listOf(null, false)) {
            assertFalse(snapshot.copy(collaborationRoles = setting).collaborationRolesForChat(agent, "work", "work", "work"))
        }
    }
}
