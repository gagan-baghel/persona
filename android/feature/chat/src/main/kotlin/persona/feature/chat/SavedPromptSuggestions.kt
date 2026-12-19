package persona.feature.chat

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.key
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.isActive
import persona.core.contracts.SessionKey
import persona.core.contracts.UIPlacementEditor
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.SavedPrompt
import persona.core.contracts.generated.UIPlacementID
import persona.core.contracts.generated.UIPlacementManagerID
import persona.core.contracts.generated.UIPlacementOwnerKind
import persona.core.contracts.generated.UIPlacementOwnerRef
import persona.core.contracts.generated.UIPlacementRegionID
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.designsystem.JChip
import persona.core.designsystem.Tokens
import persona.core.moduleapi.UIPlacementFormFactor
import persona.core.moduleapi.UIPlacementRegion
import persona.core.moduleapi.project
import persona.core.moduleapi.restoreRegion
import persona.core.moduleapi.visibilityTarget

/** The shown assistant's prompts, also used in Agent chats and chats with no built-in slash commands. */
val LocalSavedPrompts = compositionLocalOf<List<SavedPrompt>> { emptyList() }

/** The placement editor and live library for the same visit to an assistant. */
class SavedPromptPlacementSource(
    val assistant: AssistantManagerChoice.Choice,
    val editor: UIPlacementEditor,
    val prompts: () -> List<SavedPrompt>,
) {
    val owner = savedPromptDraftOwner(assistant.hubId, assistant.shown)

    fun snapshot(state: UIPlacementEditorState): UIPlacementSnapshot? =
        state.snapshot?.takeIf { state.assistant == assistant && it.layout.owner == owner }

    internal fun pinnedPrompt(form: UIPlacementFormFactor, id: String): SavedPrompt? {
        if (AssistantManagerChoice.current.value != assistant) return null
        return SavedPromptPlacement(snapshot(editor.state.value), form, prompts()).pinned.firstOrNull { it.id == id }
    }
}

val LocalSavedPromptPlacements = compositionLocalOf<SavedPromptPlacementSource?> { null }
val LocalSavedPromptDraftOwner = compositionLocalOf<UIPlacementOwnerRef?> { null }

fun savedPromptDraftOwner(hubId: String?, managerId: String): UIPlacementOwnerRef? =
    hubId?.takeIf(String::isNotBlank)?.let { UIPlacementOwnerRef(UIPlacementOwnerKind.AssistantPrivate, it, UIPlacementManagerID(managerId)) }

class SavedPromptPlacement(
    private val snapshot: UIPlacementSnapshot?,
    private val form: UIPlacementFormFactor,
    prompts: List<SavedPrompt>,
) {
    private val byPlacement = prompts.associateBy { id(it.id) }
    private val region = UIPlacementRegion(UIPlacementRegionID("core/composer.saved-prompts"), byPlacement.keys)
    private val projection = snapshot?.project(region, form)
    private val choices = projection?.entries.orEmpty().associate { it.id to it.visibility }

    val pinned: List<SavedPrompt> = projection?.entries.orEmpty().asSequence()
        .filter { it.visibility == UIPlacementVisibility.Pinned }.mapNotNull { byPlacement[it.id] }
        .take(projection?.limit?.coerceAtLeast(0) ?: prompts.size).toList()

    fun choice(promptId: String): UIPlacementVisibility = choices[id(promptId)] ?: UIPlacementVisibility.More

    fun restore() = snapshot?.restoreRegion(region, form)

    fun target(promptId: String) = snapshot?.visibilityTarget(region, form, id(promptId))

    companion object {
        fun id(promptId: String) = UIPlacementID("saved-prompt/fill_draft/$promptId")
    }
}

@Composable
internal fun PinnedSavedPromptShortcuts(
    source: SavedPromptPlacementSource,
    form: UIPlacementFormFactor,
    session: SessionKey,
    draft: ChatComposerState,
    prompts: List<SavedPrompt>,
    dictating: () -> Boolean,
) {
    if (prompts.isEmpty()) return
    key(source, form, session, draft) {
        // Leaving this draft or covering the composer retires its buttons and their callbacks.
        val scope = rememberCoroutineScope()
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            for (prompt in prompts) key(prompt.id) {
                val label = stringResource(R.string.chat_saved_prompt_fill_draft, prompt.name)
                JChip(prompt.name, Modifier.semantics { contentDescription = label }, role = Role.Button, onClick = {
                    if (scope.isActive && draft.draftLoaded && !dictating()) {
                        source.pinnedPrompt(form, prompt.id)?.let { draft.fillSavedPrompt(it.text) }
                    }
                })
            }
        }
    }
}

internal fun matchingSavedPrompts(prompts: List<SavedPrompt>, draft: String): List<SavedPrompt> {
    if (!draft.startsWith('/') || draft.any(Char::isWhitespace)) return emptyList()
    val query = draft.drop(1)
    return prompts.filter { it.name.startsWith(query, ignoreCase = true) }
}
