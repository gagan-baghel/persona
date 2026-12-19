package persona.android.ui

import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagerChoice
import persona.feature.assistant.AssistantSidebarAction
import persona.feature.assistant.AssistantSidebarHost
import persona.feature.chat.AssistDraftQueue
import persona.feature.chat.AssistDraftTarget
import persona.feature.chat.AssistDraftTextMode

class ExtensionComposeTest {
    @After fun resetManager() = AssistantManagerChoice.reset()

    @Test fun composeOnlyTargetsTheStarterEvenWithAnExistingMainConversation() {
        val main = SessionKey("mac", "main-work")
        val sidebar = AssistantSidebarHost().apply { active = main }
        val bus = AssistDraftQueue(clock = { 1_000L })

        prepareExtensionCompose("What happened?", "work", sidebar, bus)

        assertEquals("work", AssistantManagerChoice.current.value.shown)
        assertEquals(AssistantSidebarAction.ComposeNewConversation, sidebar.action)
        assertEquals(AssistDraftTarget.Starter, bus.current()!!.target)
        assertNull(bus.claim(AssistDraftTarget.Session(main)))
        assertEquals("What happened?", bus.current()!!.text)
        assertEquals(AssistDraftTextMode.Replace, bus.current()!!.textMode)
    }

    @Test fun composeWithoutAManagerUsesTheDefaultsStarterDraft() {
        AssistantManagerChoice.choose("hub", "work", "default")
        val sidebar = AssistantSidebarHost()
        val bus = AssistDraftQueue(clock = { 1_000L })

        prepareExtensionCompose("What happened?", null, sidebar, bus)

        assertEquals("default", AssistantManagerChoice.current.value.shown)
        assertEquals(AssistantSidebarAction.ComposeNewConversation, sidebar.action)
        assertEquals(AssistDraftTarget.Starter, bus.current()!!.target)
    }
}
