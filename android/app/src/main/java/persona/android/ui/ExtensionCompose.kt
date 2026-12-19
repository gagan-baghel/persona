package persona.android.ui

import java.util.UUID
import persona.core.contracts.api.AssistantManagerChoice
import persona.feature.assistant.AssistantSidebarAction
import persona.feature.assistant.AssistantSidebarHost
import persona.feature.chat.AssistDraftBus
import persona.feature.chat.AssistDraftQueue
import persona.feature.chat.AssistDraftTarget
import persona.feature.chat.AssistDraftTextMode

internal fun prepareExtensionCompose(
    text: String,
    manager: String?,
    sidebar: AssistantSidebarHost,
    bus: AssistDraftQueue = AssistDraftBus,
) {
    AssistantManagerChoice.pick(manager)
    bus.publish(id = "extension-compose:${UUID.randomUUID()}", text = text, textMode = AssistDraftTextMode.Replace)
    bus.claim(AssistDraftTarget.Starter)
    sidebar.action = AssistantSidebarAction.ComposeNewConversation
}
