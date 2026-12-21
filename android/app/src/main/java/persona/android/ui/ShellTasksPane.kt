package persona.android.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.key
import persona.android.navigation.AppNavigator
import persona.core.contracts.api.TerminalTransport
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.designsystem.LocalRootBack
import persona.core.designsystem.LocalRootLeading
import persona.core.designsystem.LocalSplitDetail
import persona.core.designsystem.SplitDetailContext
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.ResolvedRoute
import persona.feature.agents.taskskernel.CoreTaskSessionPaneSlot
import persona.feature.agents.taskskernel.TasksDetailPaneToggle
import persona.platform.notify.Notify

/**
 * Embeds the real [ShellChat] inside the wide Tasks session pane without leaving the Tasks destination,
 * injecting the detail-pane fold toggle at the start of the chat header and suppressing duplicate push
 * notifications while the session is visible.
 */
@Composable
internal fun ShellTasksSessionPane(
    slot: CoreTaskSessionPaneSlot,
    session: ShellSession,
    navigator: AppNavigator,
    feedback: AppFeedback,
    onOpenCard: (ResolvedRoute) -> Unit,
    chatTerminal: (ChatRoute) -> TerminalTransport?,
) {
    val route = ChatRoute(slot.sessionKey.machineId, slot.sessionKey.sessionId, ConversationKind.Agent)
    DisposableEffect(slot.sessionKey, session.demo) {
        if (session.demo == null) Notify.viewing(slot.sessionKey)
        onDispose { if (session.demo == null) Notify.viewing(null) }
    }
    CompositionLocalProvider(
        LocalIsSidebarRoot provides true,
        LocalRootLeading provides {
            TasksDetailPaneToggle(
                folded = slot.detailFolded,
                onToggle = slot.onToggleDetail,
            )
        },
        LocalRootBack provides null,
        LocalHomeChrome provides null,
        LocalSplitDetail provides SplitDetailContext(
            isFirstPage = true,
            listHidden = false,
            onShowList = slot.onToggleDetail,
        ),
    ) {
        key(slot.sessionKey) {
            ShellChat(
                route = route,
                session = session,
                navigator = navigator,
                feedback = feedback,
                onSessionClosed = navigator::sessionClosed,
                onOpenCard = onOpenCard,
                onGroupGone = navigator::groupGone,
                terminal = chatTerminal(route),
            )
        }
    }
}
