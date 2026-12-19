package persona.feature.files

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.Tokens

internal enum class NewItemKind {
    Folder,
    TextFile,
}

/**
 * Sheet for creating a folder (`files/mkdir`) or empty text file (`files/write` with `create=true`)
 * in the currently shown folder. Keeps the draft open with inline feedback on name errors or `409 exists`.
 */
@Composable
internal fun NewFileSheet(
    kind: NewItemKind,
    folderName: String,
    onCreate: suspend (name: String) -> String,
    onCreated: (path: String, name: String) -> Unit,
    onDismiss: () -> Unit,
    initialError: String? = null,
) {
    val resources = LocalResources.current
    val scope = rememberCoroutineScope()
    val defaultName = stringResource(
        if (kind == NewItemKind.Folder) R.string.files_new_untitled_folder else R.string.files_new_untitled_text,
    )
    var name by rememberSaveable(kind, folderName) { mutableStateOf(defaultName) }
    var error by remember(kind, folderName, initialError) { mutableStateOf(initialError) }
    var busy by remember(kind, folderName) { mutableStateOf(false) }

    val submit: () -> Unit = {
        if (!busy) {
            val trimmed = name.trim()
            val problem = nameProblem(trimmed)
            if (problem != null) {
                error = nameProblemText(resources, problem)
            } else {
                busy = true
                error = null
                scope.launch {
                    try {
                        val createdPath = onCreate(trimmed)
                        busy = false
                        onDismiss()
                        onCreated(createdPath, trimmed)
                    } catch (cancelled: CancellationException) {
                        busy = false
                        throw cancelled
                    } catch (failure: Exception) {
                        busy = false
                        error = editRefusalText(resources, editRefusal(failure, trimmed))
                    }
                }
            }
        }
    }

    val title = stringResource(
        if (kind == NewItemKind.Folder) R.string.files_new_folder else R.string.files_new_text,
    )
    val hint = stringResource(
        if (kind == NewItemKind.Folder) R.string.files_new_in_folder else R.string.files_new_in_folder_opens,
        folderName,
    )
    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.imePadding().testTag("files-new-item-sheet"),
        title = title,
        dismissible = !busy,
    ) {
        Text(hint, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        Spacer(Modifier.height(Tokens.Space.m))
        JTextField(
            value = name,
            onValueChange = {
                name = it
                if (error != null) error = null
            },
            modifier = Modifier.fillMaxWidth().testTag("files-new-item-field"),
            label = stringResource(R.string.files_rename_name),
            supportingText = error,
            singleLine = true,
            enabled = !busy,
            isError = error != null,
            autofill = false,
            keyboardOptions = KeyboardOptions(
                capitalization = KeyboardCapitalization.None,
                autoCorrectEnabled = false,
                imeAction = ImeAction.Done,
            ),
            keyboardActions = KeyboardActions(onDone = { submit() }),
        )
        Spacer(Modifier.height(Tokens.Space.l))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_cancel),
                onClick = onDismiss,
                modifier = Modifier.weight(1f),
                kind = JButtonKind.Secondary,
                enabled = !busy,
            )
            JButton(
                text = stringResource(R.string.files_new_create),
                onClick = submit,
                modifier = Modifier.weight(1f).testTag("files-new-item-submit"),
                enabled = !busy,
                loading = busy,
            )
        }
    }
}
