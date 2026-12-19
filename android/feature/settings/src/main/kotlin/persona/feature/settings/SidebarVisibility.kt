package persona.feature.settings

import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import kotlinx.coroutines.launch
import persona.core.domain.navigation.needsSidebarOptIn
import persona.core.domain.navigation.sidebarOmissions
import persona.core.domain.navigation.withTurnedOnSidebarPage
import persona.core.contracts.api.SidebarNavigationState
import persona.core.contracts.api.SidebarNavigationStore
import persona.core.contracts.api.canOmitSidebarPage
import persona.core.contracts.api.canonicalSidebarPageKey
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JToastState
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens

internal class SidebarVisibility(
    val hidden: List<SidebarOrganizerPage>,
    val editable: Boolean,
    val saving: String?,
    val change: (SidebarOrganizerPage, Boolean) -> Unit,
)

@Composable
internal fun rememberSidebarVisibility(
    store: SidebarNavigationStore,
    state: SidebarNavigationState,
    pages: List<SidebarOrganizerPage>,
    toast: JToastState,
): SidebarVisibility {
    val scope = rememberCoroutineScope()
    val resources = LocalResources.current
    var saving by remember(store) { mutableStateOf<String?>(null) }
    val hidden = remember(pages, state.prefs, state.sidebarOmitted) {
        val available = pages.associateBy { canonicalSidebarPageKey(it.key) }
        state.prefs.sidebarOmissions(state.sidebarOmitted).filter(::canOmitSidebarPage).mapNotNull { available[it] }
    }
    return SidebarVisibility(hidden, state.canEditVisibility, saving) { page, omitted ->
        if (saving == null) {
            saving = page.key
            scope.launch {
                try {
                    val current = store.state.value
                    val saved = if (!omitted && current.prefs.needsSidebarOptIn(page.key)) {
                        // Removing a default omission needs an explicit location, even after a reset.
                        store.update(current.prefs.withTurnedOnSidebarPage(page.key)) &&
                            (page.key !in current.sidebarOmitted || store.setOmitted(page.key, false))
                    } else store.setOmitted(page.key, omitted)
                    val message = when {
                        !saved -> R.string.settings_sidebar_visibility_failed
                        omitted -> R.string.settings_sidebar_hidden_done
                        else -> R.string.settings_sidebar_restored_done
                    }
                    toast.show(FeedbackNotice(resources.getString(message, page.label),
                        style = if (saved) FeedbackStyle.Success else FeedbackStyle.Error))
                } finally {
                    saving = null
                }
            }
        }
    }
}

internal fun LazyListScope.hiddenSidebarEntries(visibility: SidebarVisibility) {
    if (!visibility.editable && visibility.hidden.isEmpty()) return
    item("sidebar-hidden-header") {
        JSectionHeader(stringResource(R.string.settings_sidebar_hidden_title))
        val hint = when {
            !visibility.editable -> R.string.settings_sidebar_hidden_read_only
            visibility.hidden.isEmpty() -> R.string.settings_sidebar_hidden_empty
            else -> R.string.settings_sidebar_hidden_hint
        }
        Text(stringResource(hint), Modifier.padding(bottom = Tokens.Space.s), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
    }
    visibility.hidden.forEachIndexed { index, page ->
        item("sidebar-hidden-${page.key}") {
            JGroupItem(GroupPosition.of(index, visibility.hidden.size)) {
                val hidden = stringResource(R.string.settings_sidebar_hidden_title)
                JRow(page.label, Modifier.semantics(mergeDescendants = true) { stateDescription = hidden },
                    leadingIcon = page.icon, titleLines = Int.MAX_VALUE, trailing = {
                        if (visibility.editable) SidebarVisibilityButton(page, visibility, omitted = false)
                    })
            }
        }
    }
}

@Composable
internal fun SidebarVisibilityButton(page: SidebarOrganizerPage, visibility: SidebarVisibility, omitted: Boolean) {
    val description = stringResource(if (omitted) R.string.settings_sidebar_hide_page else R.string.settings_sidebar_restore_page, page.label)
    val busy = visibility.saving == page.key
    val saving = stringResource(R.string.settings_layout_saving)
    JButton(
        text = stringResource(if (omitted) R.string.settings_sidebar_hide else R.string.settings_sidebar_restore),
        modifier = Modifier.semantics {
            contentDescription = description
            if (busy) stateDescription = saving
        },
        kind = if (omitted) JButtonKind.Quiet else JButtonKind.Secondary,
        size = JButtonSize.Small,
        enabled = visibility.saving == null,
        loading = busy,
        onClick = { visibility.change(page, omitted) },
    )
}
