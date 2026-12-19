package persona.android.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.filterIsInstance
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.merge
import kotlinx.coroutines.flow.onStart
import persona.core.contracts.SavedPromptsEvent
import persona.core.contracts.UIPlacementEditor
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SavedPromptsApi
import persona.core.hub.HttpSavedPrompts
import persona.core.hub.OkHttpHubConnection
import persona.core.hub.UIPlacementsReader
import persona.feature.assistant.settings.LocalSavedPromptsStore
import persona.feature.assistant.settings.SavedPromptsStore
import persona.feature.chat.LocalSavedPrompts
import persona.feature.chat.LocalSavedPromptPlacements
import persona.feature.chat.SavedPromptPlacementSource

@Composable
internal fun SavedPromptsHost(connection: OkHttpHubConnection?, content: @Composable () -> Unit) {
    SavedPromptsHost(connection, connection?.http?.hubId, { manager -> connection?.let { HttpSavedPrompts(it, manager) } },
        createPlacements = { scope -> connection?.let { UIPlacementsReader(scope, it, AssistantManagerChoice.current) } },
        content = content)
}

@Composable
internal fun SavedPromptsHost(
    connection: HubConnection?, hubId: String?, api: (String?) -> SavedPromptsApi?,
    createPlacements: (CoroutineScope) -> UIPlacementEditor? = { null }, content: @Composable () -> Unit,
) {
    val placements = key(connection) {
        // The connection can be replaced while the host remains mounted.
        val scope = rememberCoroutineScope()
        remember { createPlacements(scope) }
    }
    val choice by AssistantManagerChoice.current.collectAsState()
    val store = remember(connection, hubId, choice) {
        if (connection == null || hubId != choice.hubId) null else api(choice.shown)?.let(::SavedPromptsStore)
    }
    LaunchedEffect(connection, store) {
        if (connection == null || store == null) return@LaunchedEffect
        merge(
            connection.currentHello.filterNotNull().map { Unit },
            connection.events.filterIsInstance<SavedPromptsEvent>().filter { choice.owns(it.manager) }.map { Unit },
        ).onStart {
            if (connection.currentHello.value == null) emit(Unit)
        }.collectLatest { store.refresh() }
    }
    val prompts = key(store) { store?.state?.collectAsState()?.value?.prompts.orEmpty() }
    val source = remember(store, choice, placements) {
        if (store == null || placements == null) null
        else SavedPromptPlacementSource(choice, placements) { store.state.value.prompts }
    }
    CompositionLocalProvider(
        LocalSavedPromptsStore provides store, LocalSavedPrompts provides prompts, LocalSavedPromptPlacements provides source,
        content = content,
    )
}
