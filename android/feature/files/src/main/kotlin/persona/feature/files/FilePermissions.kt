package persona.feature.files

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.api.MAX_CHMOD_MODE
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.Haptic
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JLoading
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitch
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.Tokens
import persona.core.designsystem.rememberHaptics

/**
 * Pure Unix permission bit formatting and human-readable change descriptions (#5831),
 * matching iOS `FilePermissions` / `FileModeChange` and web `FileInfo.tsx`.
 */
internal object FilePermissions {
    private val roleShifts = intArrayOf(6, 3, 0)
    private val specialBits = intArrayOf(0x800, 0x400, 0x200) // 04000, 02000, 01000

    /** Formats permission bits as `rw-r--r--` (including `s`/`S`/`t`/`T` for special bits). */
    fun symbolic(mode: Int): String = buildString(9) {
        for (i in 0..2) {
            val bits = (mode ushr roleShifts[i]) and 7
            append(if (bits and 4 != 0) 'r' else '-')
            append(if (bits and 2 != 0) 'w' else '-')
            val special = (mode and specialBits[i]) != 0
            val exec = (bits and 1) != 0
            append(
                when {
                    special && i == 2 -> if (exec) 't' else 'T'
                    special -> if (exec) 's' else 'S'
                    exec -> 'x'
                    else -> '-'
                },
            )
        }
    }

    /** Formats permission bits in octal (`644`, `000`, or `4755` when special bits are set). */
    fun octal(mode: Int): String {
        val masked = mode and 0xFFF // 0o7777
        val raw = masked.toString(8)
        return if (masked < 0x200) raw.padStart(3, '0') else raw
    }

    /** Returns the bitmask for [roleIndex] (0=Owner, 1=Group, 2=Others) and [permIndex] (0=Read, 1=Write, 2=Run). */
    fun bitMask(roleIndex: Int, permIndex: Int): Int {
        require(roleIndex in 0..2 && permIndex in 0..2)
        return 1 shl ((2 - roleIndex) * 3 + (2 - permIndex))
    }

    /** Whether [mode] grants [permIndex] (0=R, 1=W, 2=X) to [roleIndex] (0=Owner, 1=Group, 2=Others). */
    fun hasBit(mode: Int, roleIndex: Int, permIndex: Int): Boolean =
        (mode and bitMask(roleIndex, permIndex)) != 0

    /** Toggles one permission bit and clamps to the `0..0777` client-editable range. */
    fun toggleBit(mode: Int, roleIndex: Int, permIndex: Int, enabled: Boolean): Int {
        val base = mode and MAX_CHMOD_MODE
        val mask = bitMask(roleIndex, permIndex)
        return if (enabled) base or mask else base and mask.inv()
    }

    /** Plain words for one 3-bit access triplet (`0..7`). */
    fun accessText(resources: Resources, bits: Int): String = resources.getString(
        when (bits and 7) {
            7 -> R.string.files_perm_access_7
            6 -> R.string.files_perm_access_6
            5 -> R.string.files_perm_access_5
            4 -> R.string.files_perm_access_4
            3 -> R.string.files_perm_access_3
            2 -> R.string.files_perm_access_2
            1 -> R.string.files_perm_access_1
            else -> R.string.files_perm_access_0
        },
    )

    /** Plain summary of who can do what; collapses group into everyone else when both match. */
    fun summaryWords(resources: Resources, mode: Int): String {
        val owner = (mode ushr 6) and 7
        val group = (mode ushr 3) and 7
        val others = mode and 7
        return if (group == others) {
            resources.getString(R.string.files_perm_words_short, accessText(resources, owner), accessText(resources, others))
        } else {
            resources.getString(
                R.string.files_perm_words_long,
                accessText(resources, owner),
                accessText(resources, group),
                accessText(resources, others),
            )
        }
    }

    /** Human-readable diff between [fromMode] and [toMode], naming only the classes that changed. */
    fun changeSummaryWords(resources: Resources, fromMode: Int, toMode: Int): String {
        val roleNames = listOf(
            resources.getString(R.string.files_perm_owner),
            resources.getString(R.string.files_perm_group),
            resources.getString(R.string.files_perm_others),
        )
        val parts = buildList {
            for (i in 0..2) {
                val oldBits = (fromMode ushr roleShifts[i]) and 7
                val newBits = (toMode ushr roleShifts[i]) and 7
                if (oldBits != newBits) {
                    add(
                        resources.getString(
                            R.string.files_perm_change_part,
                            roleNames[i],
                            accessText(resources, oldBits),
                            accessText(resources, newBits),
                        ),
                    )
                }
            }
        }
        return parts.joinToString(" · ")
    }

    /** Code line `"rw-r--r-- · 644"`. */
    fun codeLine(mode: Int): String = "${symbolic(mode)} · ${octal(mode)}"

    /** Code diff line `"rw-r--r-- (644) → rwxr-xr-x (755)"`. */
    fun codeTransition(fromMode: Int, toMode: Int): String =
        "${symbolic(fromMode)} (${octal(fromMode)}) → ${symbolic(toMode)} (${octal(toMode)})"
}

/** Coordinates passed when opening [FilePermissionsSheet]. */
internal data class PermissionsTarget(
    val path: String,
    val initialMode: Int? = null,
    val owner: String? = null,
    val group: String? = null,
)

/**
 * 3x3 Unix permissions editor (#5831): Owner / Group / Everyone else × Read / Write / Run,
 * with octal/symbolic code readout and an explicit confirmation dialog describing what changes in words.
 */
@Composable
internal fun FilePermissionsSheet(
    target: PermissionsTarget,
    controller: FilesController,
    onChanged: (Int) -> Unit,
    onDismiss: () -> Unit,
) {
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    val haptics = rememberHaptics()
    val scope = rememberCoroutineScope()
    val name = FilesPaths.name(target.path)
    var loadedMode by remember(target.path) { mutableStateOf(target.initialMode?.and(MAX_CHMOD_MODE)) }
    var draftMode by remember(target.path) { mutableIntStateOf((target.initialMode ?: 0) and MAX_CHMOD_MODE) }
    var owner by remember(target.path) { mutableStateOf(target.owner) }
    var group by remember(target.path) { mutableStateOf(target.group) }
    var loadError by remember(target.path) { mutableStateOf<String?>(null) }
    var reloadNonce by remember(target.path) { mutableIntStateOf(0) }
    var confirming by remember(target.path) { mutableStateOf(false) }
    var saving by remember(target.path) { mutableStateOf(false) }

    LaunchedEffect(target.path, reloadNonce) {
        loadError = null
        try {
            val detail = controller.fileInfo(target.path)
            owner = detail.owner?.takeIf(String::isNotBlank) ?: owner
            group = detail.group?.takeIf(String::isNotBlank) ?: group
            if (loadedMode == null) {
                val remoteMode = detail.mode
                if (remoteMode != null) {
                    val masked = remoteMode and MAX_CHMOD_MODE
                    loadedMode = masked
                    draftMode = masked
                } else {
                    loadError = resources.getString(R.string.files_perm_unsupported)
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (loadedMode == null) {
                loadError = editRefusalText(resources, editRefusal(error, name))
            }
        }
    }

    val currentOld = loadedMode
    val dirty = currentOld != null && currentOld != draftMode

    JSheet(
        onDismiss = onDismiss,
        scrollable = true,
        dismissible = !saving,
        title = stringResource(R.string.files_perm_title, name),
        modifier = Modifier.testTag("files-permissions-sheet"),
    ) {
        when {
            currentOld == null && loadError != null -> {
                RetryState(
                    title = stringResource(R.string.files_file_failed),
                    message = loadError.orEmpty(),
                    retry = { reloadNonce++ },
                )
            }
            currentOld == null -> {
                JLoading(text = stringResource(R.string.files_info_loading))
            }
            else -> {
                FilePermissionsMatrix(
                    mode = draftMode,
                    previousMode = currentOld,
                    owner = owner,
                    group = group,
                    enabled = !saving,
                    onToggle = { row, col, enabled ->
                        draftMode = FilePermissions.toggleBit(draftMode, row, col, enabled)
                    },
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
                        enabled = !saving,
                    )
                    JButton(
                        text = stringResource(R.string.files_perm_save),
                        onClick = { confirming = true },
                        modifier = Modifier.weight(1f).testTag("files-perm-save"),
                        kind = JButtonKind.Primary,
                        enabled = dirty && !saving,
                    )
                }
            }
        }
    }

    if (confirming && currentOld != null && currentOld != draftMode) {
        val summary = FilePermissions.changeSummaryWords(resources, currentOld, draftMode)
        val codes = FilePermissions.codeTransition(currentOld, draftMode)
        JDialog(
            onDismiss = { if (!saving) confirming = false },
            title = stringResource(R.string.files_perm_confirm_title, name),
            confirm = stringResource(R.string.files_perm_confirm_action) to {
                confirming = false
                saving = true
                scope.launch {
                    try {
                        val applied = controller.chmod(target.path, draftMode)
                        saving = false
                        haptics(Haptic.Success)
                        feedback?.notice(resources.getString(R.string.files_perm_changed), FeedbackStyle.Success)
                        onChanged(applied.mode)
                        onDismiss()
                    } catch (cancelled: CancellationException) {
                        saving = false
                        throw cancelled
                    } catch (error: Exception) {
                        saving = false
                        feedback?.notice(editRefusalText(resources, editRefusal(error, name)), FeedbackStyle.Error)
                    }
                }
            },
        ) {
            Column(
                modifier = Modifier.fillMaxWidth().testTag("files-perm-confirm-dialog"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text(summary, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                Text(codes, style = PersonaTheme.type.code, color = PersonaTheme.palette.ink2)
            }
        }
    }
}

@Composable
private fun FilePermissionsMatrix(
    mode: Int,
    previousMode: Int,
    owner: String?,
    group: String?,
    enabled: Boolean,
    onToggle: (roleIndex: Int, permIndex: Int, enabled: Boolean) -> Unit,
) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val columns = listOf(
        stringResource(R.string.files_perm_read),
        stringResource(R.string.files_perm_write),
        stringResource(R.string.files_perm_run),
    )
    val roles = listOf(
        stringResource(R.string.files_perm_owner) to owner,
        stringResource(R.string.files_perm_group) to group,
        stringResource(R.string.files_perm_others) to null,
    )

    Column(Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(bottom = Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Spacer(Modifier.weight(1.65f))
            columns.forEach { column ->
                Text(
                    text = column,
                    modifier = Modifier.weight(0.85f),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    textAlign = TextAlign.Center,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        roles.forEachIndexed { rowIndex, (title, detail) ->
            if (rowIndex > 0) JDivider()
            Row(
                modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Column(Modifier.weight(1.65f)) {
                    Text(
                        text = title,
                        style = PersonaTheme.type.body,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (!detail.isNullOrBlank()) {
                        Text(
                            text = detail,
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                columns.forEachIndexed { colIndex, permLabel ->
                    val checked = FilePermissions.hasBit(mode, rowIndex, colIndex)
                    val switchLabel = stringResource(R.string.files_perm_switch_label, title, permLabel)
                    Box(
                        modifier = Modifier.weight(0.85f),
                        contentAlignment = Alignment.Center,
                    ) {
                        JSwitch(
                            checked = checked,
                            onCheckedChange = { onToggle(rowIndex, colIndex, it) },
                            enabled = enabled,
                            modifier = Modifier
                                .testTag("files-perm-$rowIndex-$colIndex")
                                .semantics { contentDescription = switchLabel },
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(Tokens.Space.m))
        Text(
            text = FilePermissions.codeLine(mode),
            style = PersonaTheme.type.code,
            color = palette.ink,
            modifier = Modifier.testTag("files-perm-code"),
        )
        Spacer(Modifier.height(Tokens.Space.xxs))
        Text(
            text = FilePermissions.summaryWords(resources, mode),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
        if (mode != previousMode) {
            Spacer(Modifier.height(Tokens.Space.xxs))
            Text(
                text = stringResource(R.string.files_perm_before, FilePermissions.codeLine(previousMode)),
                style = PersonaTheme.type.codeSmall,
                color = palette.ink3,
                modifier = Modifier.testTag("files-perm-before"),
            )
        }
        Spacer(Modifier.height(Tokens.Space.s))
        Text(
            text = stringResource(R.string.files_perm_run_hint),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
        )
    }
}
