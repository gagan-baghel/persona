package persona.android.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import persona.core.contracts.GroupKeys
import persona.core.contracts.Hello
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ExtensionConversationHost
import persona.core.contracts.api.ExtensionConversationOrigin
import persona.core.contracts.api.ExtensionConversationVisit
import persona.core.designsystem.currentAssistant
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.ExtensionUiRoute
import persona.core.navigation.Navigator
import persona.feature.settings.ExtensionConversationPage
import persona.feature.settings.SettingsServices

/** Supply a real presenter around the shell to opt in. The ordinary page remains available without one. */
internal val LocalExtensionConversationHost = compositionLocalOf<ExtensionConversationHost?> { null }

internal fun ExtensionConversationHost.negotiatedFor(hello: Hello): ExtensionConversationHost? =
    takeIf { "extension_ui_conversation_v1" in hello.features && presentations.isNotEmpty() }

@Composable
internal fun rememberExtensionConversationPage(
    session: ShellSession,
    services: SettingsServices,
    navigator: Navigator,
    route: ExtensionUiRoute,
): ExtensionConversationPage? {
    val presenter = LocalExtensionConversationHost.current ?: return null
    if (services.demo || route.notificationActionToken != null) return null
    val assistant = currentAssistant()
    val roster = assistant.roster ?: return null
    val defaultManager = roster.defaultId.takeIf { it.isNotBlank() } ?: return null
    val manager = route.manager ?: defaultManager
    val owner = roster.manager(manager) ?: return null
    if (!owner.online || owner.hidden || owner.isInstalling || manager != assistant.id) return null
    val origin = ExtensionConversationOrigin(session.identity, manager, route.extensionId, route.uiId)
    val connection = session.connection
    val socket by connection.currentHello.collectAsState()
    val hello = socket ?: return null
    val host = presenter.negotiatedFor(hello.hello) ?: return null
    if (!host.available(origin)) return null
    val binding = services.binding ?: return null
    val pairing by binding.collectAsState()
    if (pairing?.identity != origin.account) return null
    val namespace = assistant.group
    val generation = assistant.choice.generation
    return remember(session, navigator, host, host.presentations, origin, defaultManager, hello, generation, namespace) {
        ExtensionConversationPage(origin, host, ownerCurrent = {
            binding.value?.identity == origin.account && connection.currentHello.value === hello &&
                connection.state.value == ConnectionState.Online && AssistantManagerChoice.current.value.generation == generation &&
                session.groups.groups.value.any { it.selected && it.namespace == namespace }
        }) { visit, key ->
            val actions = session.actions ?: return@ExtensionConversationPage false
            if ("sessions_lookup" !in hello.hello.features) return@ExtensionConversationPage false
            openExtensionConversation(visit, key, namespace, defaultManager, actions::completeRow, navigator::navigate)
        }
    }
}

/** The host verified the object binding. Confirm its exact Assistant row on the originating hub before navigating. */
internal suspend fun openExtensionConversation(
    visit: ExtensionConversationVisit,
    bound: SessionKey,
    namespace: String?,
    defaultManager: String,
    lookup: suspend (Session) -> Session?,
    navigate: (ChatRoute) -> Unit,
): Boolean {
    if (!visit.isCurrent() || bound.machineId.isBlank() || bound.sessionId.isBlank() ||
        GroupKeys.namespaceOf(bound.machineId) != null) return false
    val key = GroupKeys.key(bound, namespace)
    val row = lookup(Session(key.machineId, key.sessionId)) ?: return false
    currentCoroutineContext().ensureActive()
    if (!visit.isCurrent() || row.key != key || !row.assistant || row.deleted || row.isSpace ||
        (row.manager ?: defaultManager) != visit.origin.manager) return false
    navigate(ChatRoute(key.machineId, key.sessionId, ConversationKind.Assistant))
    return true
}
