package persona.feature.files

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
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
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionPathStat
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy

/** Target entry shown in [FileInfoSheet]. */
internal data class FileInfoTarget(
    val path: String,
    val entry: SessionFileEntry? = null,
)

/**
 * File / folder Info sheet (#5827): kind, location, size or item count, created / modified / changed times,
 * owner & group, permissions in words and code (non-Windows), symlink target / real location jump, and Copy Path.
 */
@Composable
internal fun FileInfoSheet(
    target: FileInfoTarget,
    controller: FilesController,
    home: String?,
    machineOs: String?,
    onOpenPermissions: (PermissionsTarget) -> Unit,
    onGoToRealLocation: (realPath: String, isDir: Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    val resources = LocalResources.current
    val locale = currentLocale
    val copy = rememberCopy()
    val pathCopied = stringResource(R.string.files_path_copied)
    val name = FilesPaths.name(target.path)
    var detail by remember(target.path) { mutableStateOf<SessionPathStat?>(null) }
    var loading by remember(target.path) { mutableStateOf(controller.readsFileInfo) }
    var loadError by remember(target.path) { mutableStateOf<String?>(null) }

    LaunchedEffect(target.path) {
        if (!controller.readsFileInfo) {
            loading = false
            return@LaunchedEffect
        }
        loading = true
        loadError = null
        try {
            detail = controller.fileInfo(target.path)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            loadError = filesLoadError(resources, error)
        } finally {
            loading = false
        }
    }

    val isDir = when (detail?.kind) {
        "dir" -> true
        "file", "link" -> false
        else -> target.entry?.dir == true
    }
    val isSymlink = detail?.symlink == true || target.entry?.symlink == true
    val isBroken = detail?.linkBroken == true || target.entry?.linkBroken == true
    val linkTarget = detail?.linkTarget?.takeIf(String::isNotBlank) ?: target.entry?.linkTarget?.takeIf(String::isNotBlank)
    val linkReal = detail?.linkReal?.takeIf(String::isNotBlank)
    val isWindows = FilesNavPaths.isWindowsOs(machineOs)
    val mode = detail?.mode
    val canChangeMode = FilesNavPaths.canChangePermissions(
        path = target.path,
        home = home,
        os = machineOs,
        hubSupportsChmod = controller.changesPermissions,
        isSymlink = isSymlink,
    )
    val kindLabel = fileInfoKindLabel(resources, isDir = isDir, isSymlink = isSymlink, isBroken = isBroken)
    val parentFolder = FilesPaths.parent(target.path) ?: "/"
    val shownSize = detail?.size?.takeIf { !isDir && (detail?.kind != "missing" || target.entry == null) }
        ?: target.entry?.takeIf { !it.dir }?.size

    JSheet(
        onDismiss = onDismiss,
        scrollable = true,
        title = stringResource(R.string.files_info_title, name),
        modifier = Modifier.testTag("files-info-sheet"),
    ) {
        FileInfoHeader(name = name, kindLabel = kindLabel, isDir = isDir, isBroken = isBroken, loading = loading)

        if (isSymlink && linkTarget != null) {
            Spacer(Modifier.height(Tokens.Space.m))
            JSectionHeader(stringResource(R.string.files_info_link_section))
            FileInfoRow(stringResource(R.string.files_info_link_says), linkTarget, mono = true)
            if (isBroken) {
                Text(
                    text = stringResource(R.string.files_info_link_missing),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.danger.text,
                    modifier = Modifier.padding(vertical = Tokens.Space.xs).testTag("files-info-link-broken"),
                )
            } else if (linkReal != null) {
                JDivider()
                FileInfoRow(
                    label = stringResource(R.string.files_info_real_location),
                    value = FilesNavPaths.tilde(linkReal, home),
                    mono = true,
                )
                Spacer(Modifier.height(Tokens.Space.s))
                JButton(
                    text = stringResource(R.string.files_info_go_real),
                    onClick = {
                        onDismiss()
                        onGoToRealLocation(linkReal, isDir)
                    },
                    modifier = Modifier.fillMaxWidth().testTag("files-info-go-real"),
                    kind = JButtonKind.Secondary,
                    icon = PersonaIcons.openExternal,
                )
            }
        }

        Spacer(Modifier.height(Tokens.Space.m))
        FileInfoRow(
            label = stringResource(R.string.files_info_location),
            value = FilesNavPaths.tilde(parentFolder, home),
            mono = true,
        )
        if (isDir) {
            detail?.items?.let { count ->
                JDivider()
                val formattedCount = LocalizedFormats.number(count.toLong(), locale)
                val itemsText = if (detail?.itemsMore == true) {
                    pluralStringResource(R.plurals.files_info_items_more, count, formattedCount)
                } else {
                    pluralStringResource(R.plurals.files_info_items, count, formattedCount)
                }
                FileInfoRow(stringResource(R.string.files_info_contents), itemsText)
            }
        } else if (shownSize != null) {
            JDivider()
            val formattedBytes = LocalizedFormats.number(shownSize, locale)
            val sizeText = if (shownSize >= 1024L) {
                stringResource(R.string.files_info_size_bytes, fileSize(shownSize, locale), formattedBytes)
            } else {
                stringResource(R.string.files_info_bytes, formattedBytes)
            }
            FileInfoRow(stringResource(R.string.files_info_size), sizeText)
        }

        fullDate(detail?.birthtime, locale)?.let { created ->
            JDivider()
            FileInfoRow(stringResource(R.string.files_info_created), created)
        }
        fullDate(detail?.mtime ?: target.entry?.mtime, locale)?.let { modified ->
            JDivider()
            FileInfoRow(stringResource(R.string.files_info_modified), modified)
        }
        fullDate(detail?.ctime, locale)?.let { changed ->
            JDivider()
            FileInfoRow(stringResource(R.string.files_info_changed), changed)
        }

        if (!isWindows && mode != null) {
            Spacer(Modifier.height(Tokens.Space.m))
            JSectionHeader(stringResource(R.string.files_info_permissions_section))
            FileInfoRow(
                label = stringResource(R.string.files_info_who),
                value = FilePermissions.summaryWords(resources, mode),
            )
            val ownerName = detail?.owner?.takeIf(String::isNotBlank)
            val groupName = detail?.group?.takeIf(String::isNotBlank)
            if (ownerName != null) {
                JDivider()
                val ownerDisplay = if (groupName != null) {
                    stringResource(R.string.files_info_owner_group, ownerName, groupName)
                } else {
                    ownerName
                }
                FileInfoRow(stringResource(R.string.files_info_owner), ownerDisplay)
            } else if (groupName != null) {
                JDivider()
                FileInfoRow(stringResource(R.string.files_info_group), groupName)
            }
            JDivider()
            FileInfoRow(
                label = stringResource(R.string.files_info_code),
                value = FilePermissions.codeLine(mode),
                mono = true,
            )
            if (canChangeMode) {
                Spacer(Modifier.height(Tokens.Space.s))
                JButton(
                    text = stringResource(R.string.files_info_change_permissions),
                    onClick = {
                        onDismiss()
                        onOpenPermissions(
                            PermissionsTarget(
                                path = target.path,
                                initialMode = mode,
                                owner = ownerName,
                                group = groupName,
                            ),
                        )
                    },
                    modifier = Modifier.fillMaxWidth().testTag("files-info-change-permissions"),
                    kind = JButtonKind.Secondary,
                    icon = PersonaIcons.protection,
                )
            }
        }

        Spacer(Modifier.height(Tokens.Space.m))
        JButton(
            text = stringResource(R.string.files_copy_path),
            onClick = { copy(target.path, pathCopied) },
            modifier = Modifier.fillMaxWidth().testTag("files-info-copy-path"),
            kind = JButtonKind.Secondary,
            icon = PersonaIcons.copy,
        )

        val note = when {
            loadError != null -> loadError
            !controller.readsFileInfo -> stringResource(R.string.files_info_update_hub)
            detail?.kind == "missing" -> stringResource(R.string.files_info_missing)
            detail != null && detail?.detailed != true -> stringResource(R.string.files_info_update_node)
            else -> null
        }
        if (note != null) {
            Spacer(Modifier.height(Tokens.Space.s))
            Text(note, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        }
    }
}

@Composable
private fun FileInfoHeader(
    name: String,
    kindLabel: String,
    isDir: Boolean,
    isBroken: Boolean,
    loading: Boolean,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier.fillMaxWidth(),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        JIcon(
            icon = when {
                isBroken -> PersonaIcons.error
                isDir -> PersonaIcons.folder
                else -> fileIcon(name)
            },
            contentDescription = null,
            size = Tokens.Size.icon,
            tint = when {
                isBroken -> palette.danger.text
                isDir -> palette.accent
                else -> palette.ink2
            },
            decorative = true,
        )
        Text(
            text = kindLabel,
            style = PersonaTheme.type.caption,
            color = if (isBroken) palette.danger.text else palette.ink2,
        )
        if (loading) {
            JLoading(text = stringResource(R.string.files_info_loading))
        }
    }
}

@Composable
private fun FileInfoRow(label: String, value: String, mono: Boolean = false) {
    val palette = PersonaTheme.palette
    Row(
        modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.s),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        Text(
            text = label,
            style = PersonaTheme.type.body,
            color = palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = value,
            modifier = Modifier.weight(1f),
            style = if (mono) PersonaTheme.type.code else PersonaTheme.type.body,
            color = palette.ink,
            textAlign = TextAlign.End,
            maxLines = 3,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

internal fun fileInfoKindLabel(
    resources: Resources,
    isDir: Boolean,
    isSymlink: Boolean,
    isBroken: Boolean,
): String = when {
    isBroken -> resources.getString(R.string.files_info_kind_broken)
    isSymlink && isDir -> resources.getString(R.string.files_info_kind_link_folder)
    isSymlink -> resources.getString(R.string.files_info_kind_link_file)
    isDir -> resources.getString(R.string.files_info_kind_folder)
    else -> resources.getString(R.string.files_info_kind_file)
}
