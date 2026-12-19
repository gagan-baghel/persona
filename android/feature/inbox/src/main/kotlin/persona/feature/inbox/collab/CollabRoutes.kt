package persona.feature.inbox.collab

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.createSavedStateHandle
import androidx.lifecycle.repeatOnLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.api.HubNotice
import persona.core.contracts.generated.GroupID
import persona.core.designsystem.JDialog
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.text
import persona.core.navigation.Navigator
import persona.feature.inbox.InboxRepository
import persona.feature.inbox.R

@Serializable @SerialName("persona.feature.inbox.CollabGroupsRoute")
data class CollabGroupsRoute(val owner: String) : NavKey

@Serializable @SerialName("persona.feature.inbox.CollabThreadRoute")
data class CollabThreadRoute(val owner: String, val groupId: String) : NavKey

internal fun EntryProviderScope<NavKey>.collabEntries(navigator: Navigator, source: @Composable () -> InboxRepository) {
    entry<CollabGroupsRoute> { route -> CollabPage(source(), route.owner, null, navigator) }
    entry<CollabThreadRoute> { route -> CollabPage(source(), route.owner, GroupID(route.groupId), navigator) }
}

/** This handle follows the pairing and manager across process death. The socket generation is process-local. */
private class CollabDraftState(val saved: SavedStateHandle) : ViewModel()

@Composable
private fun CollabPage(repository: InboxRepository, owner: String, group: GroupID?, navigator: Navigator) {
    val active by repository.collaboration.collectAsStateWithLifecycle()
    val workspace = active
    if (workspace == null || workspace.owner != owner || !workspace.isCurrent()) {
        JListPage(stringResource(R.string.inbox_collab_title), onBack = navigator::back) {
            item {
                if (workspace == null) JLoading() else JNotice(stringResource(R.string.inbox_collab_switched))
            }
        }
        return
    }
    key(owner, group) {
        val draft: CollabDraftState = viewModel { CollabDraftState(createSavedStateHandle()) }
        val model: CollabModel = viewModel(key = "collab:$owner:${workspace.generation}:${group?.raw.orEmpty()}") {
            CollabModel(workspace, group, draft.saved)
        }
        val lifecycle = LocalLifecycleOwner.current.lifecycle
        LaunchedEffect(model, lifecycle) {
            lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { model.observe() }
        }
        val state by model.state.collectAsStateWithLifecycle()
        if (group == null) CollabGroupsScreen(model, state, navigator::back) { id ->
            navigator.navigate(CollabThreadRoute(owner, id.raw))
        } else CollabThreadScreen(model, state, navigator::back)
    }
}

@Composable
internal fun DraftConflictNotice(replace: () -> Unit) {
    var confirm by remember { mutableStateOf(false) }
    val label = stringResource(R.string.inbox_collab_use_saved)
    JNotice(CollabProblem.DraftChanged.description(), actionLabel = label, onAction = { confirm = true })
    if (confirm) JDialog(
        onDismiss = { confirm = false },
        title = label,
        text = stringResource(R.string.inbox_collab_use_saved_effect),
        confirm = label to { confirm = false; replace() },
        destructive = true,
    )
}

@Composable
internal fun CollabProblem.description(): String {
    val label = when (this) {
        CollabProblem.AppTooOld -> return HubNotice.text(HubNotice.AppTooOld).text()
        CollabProblem.HubTooOld -> return HubNotice.text(HubNotice.HubTooOld).text()
        CollabProblem.Unsupported -> R.string.inbox_collab_unsupported
        CollabProblem.Disabled -> R.string.inbox_collab_disabled
        CollabProblem.NoAccess -> R.string.inbox_collab_forbidden
        CollabProblem.DeviceRequired -> R.string.inbox_collab_device_required
        CollabProblem.Invalid -> R.string.inbox_collab_invalid
        CollabProblem.Conflict -> R.string.inbox_collab_conflict
        CollabProblem.Limit -> R.string.inbox_collab_limit
        CollabProblem.Unavailable -> R.string.inbox_collab_unavailable
        CollabProblem.Network -> R.string.inbox_collab_network
        CollabProblem.Gone -> R.string.inbox_collab_gone
        CollabProblem.WrongSource -> R.string.inbox_collab_source
        CollabProblem.CreateUnknown -> R.string.inbox_collab_creation_unconfirmed
        CollabProblem.SendUnknown -> R.string.inbox_collab_send_unconfirmed
        CollabProblem.ReadFailed -> R.string.inbox_collab_read_failed
        CollabProblem.MembershipChanged -> R.string.inbox_collab_members_changed
        CollabProblem.InvalidResponse -> R.string.inbox_collab_invalid_response
        CollabProblem.DraftStorage -> R.string.inbox_collab_draft_failed
        CollabProblem.DraftChanged -> R.string.inbox_collab_draft_changed
        CollabProblem.TooLong -> R.string.inbox_collab_too_long
    }
    return stringResource(label)
}

@Composable
internal fun CollabLoadNotice(problem: CollabProblem, refresh: () -> Unit) {
    if (problem.requiresUpdate) JNotice(problem.description())
    else JNotice(problem.description(), actionLabel = stringResource(R.string.inbox_collab_retry), onAction = refresh)
}
