package persona.feature.inbox.collab

import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import persona.core.contracts.generated.GroupID
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.moduleapi.SecondaryAction.NewCollaboration
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.feature.inbox.R
import persona.feature.inbox.displayTime

@Composable
internal fun CollabGroupsScreen(model: CollabModel, state: CollabState, back: () -> Unit, open: (GroupID) -> Unit) {
    val workspace = model.workspace
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.Messages)
    val drafts = rememberSaveableStateHolder()
    var creating by rememberSaveable { mutableStateOf(false) }
    var changing by rememberSaveable { mutableStateOf<Boolean?>(null) }
    var more by remember(placement.more(NewCollaboration)) { mutableStateOf(false) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val currentOpen by rememberUpdatedState(open)
    LaunchedEffect(state.created, lifecycle) {
        val id = state.created ?: return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            if (workspace.isCurrent() && model.state.value.created == id) {
                creating = false
                drafts.removeState(workspace.owner)
                model.opened()
                currentOpen(id)
            }
        }
    }
    val conflicted = state.draftError == CollabProblem.DraftChanged
    val unknown = state.actionProblem == CollabProblem.CreateUnknown
    val canCreate = state.writable && placement.shown(NewCollaboration) && !unknown && !conflicted
    val createLabel = stringResource(R.string.inbox_collab_new)
    val retry = stringResource(R.string.inbox_collab_retry)
    val create = { creating = true }
    JListPage(
        title = stringResource(R.string.inbox_collab_title),
        modifier = Modifier.testTag("collab-groups"),
        onBack = back,
        onRefresh = model::refresh,
        refreshing = state.loading && state.settings != null,
        actions = {
            if (canCreate) {
                if (placement.pinned(NewCollaboration)) JIconButton(PersonaIcons.add, createLabel, create)
                else JIconButton(PersonaIcons.more, stringResource(R.string.inbox_more), { more = true })
            }
        },
    ) {
        state.settings?.let { setting ->
            item("setting") {
                JSwitchRow(
                    title = stringResource(R.string.inbox_collab_setting),
                    checked = setting.enabled,
                    onCheckedChange = { changing = it },
                    enabled = setting.writable && !state.verifyingSource && state.action == null && !(unknown && setting.enabled),
                    subtitle = stringResource(if (!setting.writable) R.string.inbox_collab_read_only
                        else if (setting.enabled) R.string.inbox_collab_setting_on else R.string.inbox_collab_setting_off),
                    titleLines = Int.MAX_VALUE,
                    subtitleLines = Int.MAX_VALUE,
                )
            }
        }
        if (state.loading && state.settings == null) item("loading") { JLoading() }
        state.draftError?.let { error ->
            item("draft-error") {
                if (conflicted) DraftConflictNotice(model::useSavedDraft) else JNotice(error.description())
            }
        }
        state.problem?.let { error ->
            item("load-error") { CollabLoadNotice(error, model::refresh) }
        }
        state.actionProblem?.takeIf { (!creating || unknown) && it != state.draftError }?.let { error ->
            item("write-error") {
                if (unknown && !state.loading && state.problem == null && state.ready)
                    JNotice(error.description(), actionLabel = stringResource(R.string.inbox_collab_checked), onAction = model::acknowledgeCreation)
                else JNotice(error.description(), actionLabel = retry, onAction = model::refresh)
            }
        }
        if (state.ready && state.groups.isEmpty() && !state.loading && state.problem == null) {
            item("empty") {
                JEmptyState(
                    stringResource(R.string.inbox_collab_empty), stringResource(R.string.inbox_collab_empty_hint),
                    icon = PersonaIcons.groupChat,
                    action = if (canCreate && placement.pinned(NewCollaboration)) ({ JButton(createLabel, create) }) else null,
                )
            }
        }
        itemsIndexed(state.groups, key = { _, row -> "group:${row.id}" }) { index, row ->
            val resources = LocalResources.current
            MessageItem(
                sender = row.name,
                title = row.preview.ifBlank { stringResource(R.string.inbox_collab_no_messages) },
                time = row.updatedAt?.let { displayTime(it, currentLocale, resources) },
                onClick = { if (workspace.isCurrent()) open(GroupID(row.id)) },
                position = GroupPosition.of(index, state.groups.size),
                avatarIcon = PersonaIcons.groupChat,
                status = if (row.unread > 0 || row.markedUnread == true) Status.Unread else null,
                unread = row.unread,
                stackTitleTimeAtLargeText = true,
            )
        }
        if (!state.nextCursor.isNullOrBlank()) item("more") {
            JTextButton(stringResource(R.string.inbox_collab_more), model::more, Modifier.padding(vertical = Tokens.Space.s),
                enabled = !state.loading, loading = state.loading)
        }
    }

    if (more && canCreate && placement.more(NewCollaboration)) JActionSheet(
        title = stringResource(R.string.inbox_collab_title),
        onDismiss = { more = false },
        actions = listOf(JAction(createLabel, PersonaIcons.add, onClick = create)),
    )
    changing?.let { enabled ->
        val dismiss = { changing = null }
        JDialog(
            onDismiss = dismiss,
            confirmEnabled = state.settings?.writable == true && state.settings.enabled != enabled &&
                !state.verifyingSource && state.action == null && !(unknown && !enabled),
            title = stringResource(if (enabled) R.string.inbox_collab_enable_question else R.string.inbox_collab_disable_question),
            text = stringResource(if (enabled) R.string.inbox_collab_enable_effect else R.string.inbox_collab_disable_effect),
            confirm = stringResource(if (enabled) R.string.inbox_collab_enable else R.string.inbox_collab_disable) to {
                dismiss()
                model.setEnabled(enabled)
            },
        )
    }
    if (creating && !unknown && !conflicted && state.ready && state.settings?.writable == true && placement.shown(NewCollaboration) && state.created == null) {
        drafts.SaveableStateProvider(workspace.owner) {
            NewCollabGroupSheet(
                workspace.candidates, state.action == CollabAction.Create,
                (state.draftError ?: state.actionProblem)?.description(),
                onSubmit = if (canCreate) model::create else null,
                onDismiss = { creating = false },
            )
        }
    }
    LaunchedEffect(unknown, conflicted) { if (unknown || conflicted) creating = false }
}
