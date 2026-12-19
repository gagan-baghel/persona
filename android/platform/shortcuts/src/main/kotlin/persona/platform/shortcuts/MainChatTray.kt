package persona.platform.shortcuts

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import persona.core.contracts.FeedItem
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantInboxDraft

/**
 * What the main conversation's Needs you is made of besides its sessions and cards (#23995): the selected hub group's
 * to-dos, plans and conversation feeds (the tasks store the chat page reads), the cards put off for later, the Inbox's
 * reply drafts, whether the hub folds sessions into a hierarchy, and the to-dos restored from Shelved on this device.
 * [MainChatWidget] feeds them to the same projection as the in-app tray ([persona.core.domain.tasks.trayNeedsYou]).
 */
data class MainChatTray(
    val todos: List<Todo> = emptyList(),
    val plans: Collection<TaskPlan> = emptyList(),
    val feeds: Map<String, List<FeedItem>> = emptyMap(),
    val later: Set<String> = emptySet(),
    val inboxDrafts: List<AssistantInboxDraft> = emptyList(),
    val hierarchy: Boolean = false,
    val restored: Map<String, Long> = emptyMap(),
)

/** Where [MainChatTray] comes from: the app wires it to the selected group's tasks store and Inbox. */
interface MainChatTraySource {
    /** Null while no hub group with a tasks store is open: the widget then counts the cards alone. */
    val tray: StateFlow<MainChatTray?>

    /** Reads [conversation]'s feed (its plans and drafts) when no page has read it yet this run. */
    fun load(conversation: String)

    /** No tasks store (tests, a build without one). */
    object None : MainChatTraySource {
        override val tray: StateFlow<MainChatTray?> = MutableStateFlow(null)
        override fun load(conversation: String) = Unit
    }
}
