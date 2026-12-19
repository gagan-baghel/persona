package persona.feature.files

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import persona.core.designsystem.JAction
import persona.core.designsystem.JChip
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** One folder segment in the file browser's path bar (#5827). */
internal data class FilesNavSegment(
    val title: String,
    val path: String,
    val isHome: Boolean = false,
    val isSession: Boolean = false,
)

/**
 * Pure navigation and capability rules for the File page (#5827, #5831):
 * - Path bar segments anchored at home (`~`) when inside home, otherwise at `/`.
 * - Session folder tagging and home-relative display (`~`).
 * - Permission editability gating (hidden on Windows, symlinks, non-writable folders, and home itself).
 */
internal object FilesNavPaths {
    const val HISTORY_LIMIT = 50

    /** Whether [os] names a Windows machine (which exposes no Unix permission bits). */
    fun isWindowsOs(os: String?): Boolean = os?.trim()?.equals("windows", ignoreCase = true) == true

    /** Whether [path] is the machine's home directory itself. */
    fun isHomeDirectory(path: String, home: String?): Boolean {
        val normPath = FilesPaths.normalize(path)
        if (normPath == "~") return true
        val normHome = cleanHome(home) ?: return false
        return normPath == normHome
    }

    /**
     * Whether Unix permissions can be changed for [path] (#5831):
     * requires `file_chmod`, a non-Windows machine, a non-symlink target, a writable location, and not the home itself
     * (`server/internal/node/filemake.go` refuses `chmod` on home with `409 read_only`).
     */
    fun canChangePermissions(
        path: String,
        home: String?,
        os: String?,
        hubSupportsChmod: Boolean,
        isSymlink: Boolean = false,
    ): Boolean {
        if (!hubSupportsChmod || isWindowsOs(os) || isSymlink) return false
        if (isHomeDirectory(path, home)) return false
        return FilesPaths.isWritable(path, home)
    }

    /** Replaces a leading [home] prefix in [path] with `~` for display. */
    fun tilde(path: String, home: String?): String {
        val normPath = FilesPaths.normalize(path)
        val normHome = cleanHome(home) ?: return normPath
        return when {
            normPath == normHome -> "~"
            normPath.startsWith("$normHome/") -> "~" + normPath.removePrefix(normHome)
            else -> normPath
        }
    }

    /** Short display name for a folder (`~` for home, `/` for root, otherwise the last segment). */
    fun folderName(path: String, home: String?): String {
        val shortened = tilde(path, home)
        return if (shortened == "~") "~" else FilesPaths.name(shortened)
    }

    /**
     * Builds path bar segments for [shown]: starts from home (`~`) when [shown] is inside [home] (or already uses `~`),
     * otherwise starts from `/`. Marks the segment matching [sessionFolder] with [FilesNavSegment.isSession].
     */
    fun segments(shown: String, home: String?, sessionFolder: String?): List<FilesNavSegment> {
        val normShown = FilesPaths.normalize(shown.ifBlank { "/" })
        val normHome = cleanHome(home)
        val normSession = sessionFolder?.trim()?.takeIf { it.startsWith("/") || FilesPaths.isHome(it) }?.let { raw ->
            val normalized = FilesPaths.normalize(raw)
            if (normHome != null && FilesPaths.isHome(normalized)) {
                val tail = normalized.removePrefix("~").trimStart('/')
                if (tail.isEmpty()) normHome else joinRemotePath(normHome, tail)
            } else {
                normalized
            }
        }
        fun matchesSession(candidate: String): Boolean {
            if (normSession == null) return false
            if (candidate == normSession) return true
            if (normHome != null && FilesPaths.isHome(candidate)) {
                val tail = candidate.removePrefix("~").trimStart('/')
                val expanded = if (tail.isEmpty()) normHome else joinRemotePath(normHome, tail)
                return expanded == normSession
            }
            return false
        }

        if (normHome != null && FilesPaths.isWithin(normShown, normHome)) {
            val homePath: String = normHome
            val out = mutableListOf(
                FilesNavSegment(title = "~", path = homePath, isHome = true, isSession = matchesSession(homePath)),
            )
            val tail = normShown.removePrefix(homePath).trim('/')
            var at = homePath
            if (tail.isNotEmpty()) {
                for (part in tail.split('/').filter(String::isNotEmpty)) {
                    at = joinRemotePath(at, part)
                    out += FilesNavSegment(title = part, path = at, isSession = matchesSession(at))
                }
            }
            return out
        }

        if (FilesPaths.isHome(normShown)) {
            val out = mutableListOf(
                FilesNavSegment(title = "~", path = "~", isHome = true, isSession = matchesSession("~")),
            )
            val tail = normShown.removePrefix("~").trim('/')
            var at = "~"
            if (tail.isNotEmpty()) {
                for (part in tail.split('/').filter(String::isNotEmpty)) {
                    at = joinRemotePath(at, part)
                    out += FilesNavSegment(title = part, path = at, isSession = matchesSession(at))
                }
            }
            return out
        }

        val out = mutableListOf(
            FilesNavSegment(title = "/", path = "/", isSession = matchesSession("/")),
        )
        val tail = normShown.trim('/')
        var at = ""
        if (tail.isNotEmpty()) {
            for (part in tail.split('/').filter(String::isNotEmpty)) {
                at = "$at/$part"
                out += FilesNavSegment(title = part, path = at, isSession = matchesSession(at))
            }
        }
        return out
    }

    private fun cleanHome(home: String?): String? {
        val trimmed = home?.trim()?.takeIf { it.isNotEmpty() } ?: return null
        val normalized = FilesPaths.normalize(trimmed)
        return normalized.takeUnless { it == "/" || !it.startsWith("/") }
    }
}

/**
 * Top browser controls (#5827):
 * Row 1: Back, Forward, Up, Home + scrollable path bar from home (`~`) or `/`, with Session and Read only tags.
 * Row 2: Find-by-name field + New (`+`) menu + Folder actions (`⋯`).
 */
@Composable
internal fun FilesBrowserChrome(
    state: FilesState,
    home: String?,
    sessionFolder: String?,
    writable: Boolean,
    findQuery: String,
    onFindQueryChange: (String) -> Unit,
    onBackNav: () -> Unit,
    onForwardNav: () -> Unit,
    onUp: () -> Unit,
    onHome: () -> Unit,
    onPickPath: (String) -> Unit,
    createActions: List<JAction>,
    createMenuOpen: Boolean,
    onCreateMenuChange: (Boolean) -> Unit,
    onSingleCreate: () -> Unit,
    hasFolderActions: Boolean,
    onOpenFolderActions: () -> Unit,
) {
    val shown = state.directory?.path?.ifBlank { state.here } ?: state.here
    val segments = FilesNavPaths.segments(shown, home, sessionFolder)
    val homeTarget = home?.trim()?.takeIf { it.isNotEmpty() }?.let(FilesPaths::normalize)
    val startsWithHome = segments.firstOrNull()?.isHome == true
    val showHomeShortcut = homeTarget != null && !startsWithHome
    val folderLabel = FilesNavPaths.folderName(shown, home)
    val homeDescription = stringResource(R.string.files_nav_home)
    val listState = rememberLazyListState()

    LaunchedEffect(segments.size, shown, writable) {
        if (segments.isNotEmpty()) {
            val targetIndex = if (!writable && state.directory != null) segments.size else segments.lastIndex
            listState.animateScrollToItem(targetIndex)
        }
    }

    Column(Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JIconButton(
                icon = PersonaIcons.back,
                contentDescription = stringResource(R.string.files_nav_back),
                onClick = onBackNav,
                enabled = state.canGoBack,
                modifier = Modifier.testTag("files-nav-back"),
            )
            JIconButton(
                icon = PersonaIcons.forward,
                contentDescription = stringResource(R.string.files_nav_forward),
                onClick = onForwardNav,
                enabled = state.canGoForward,
                modifier = Modifier.testTag("files-nav-forward"),
            )
            JIconButton(
                icon = PersonaIcons.queueUp,
                contentDescription = stringResource(R.string.files_up),
                onClick = onUp,
                enabled = state.parent != null,
                modifier = Modifier.testTag("files-nav-up"),
            )
            if (showHomeShortcut) {
                JIconButton(
                    icon = PersonaIcons.home,
                    contentDescription = homeDescription,
                    onClick = onHome,
                    modifier = Modifier.testTag("files-nav-home"),
                )
            }
            LazyRow(
                modifier = Modifier.weight(1f).testTag("files-path-bar"),
                state = listState,
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                itemsIndexed(segments, key = { _, segment -> segment.path }) { index, segment ->
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        if (index > 0) {
                            JIcon(
                                icon = PersonaIcons.disclosure,
                                contentDescription = null,
                                size = Tokens.Size.markS,
                                tint = PersonaTheme.palette.ink3,
                                decorative = true,
                            )
                        }
                        val current = index == segments.lastIndex
                        JChip(
                            text = if (segment.isHome) "~" else segment.title,
                            selected = current,
                            onClick = if (current) null else ({ onPickPath(segment.path) }),
                            icon = if (segment.isHome) PersonaIcons.home else null,
                            role = Role.Button,
                            modifier = Modifier
                                .testTag(if (segment.isHome) "files-crumb-home" else "files-crumb-${segment.title}")
                                .then(if (segment.isHome) Modifier.semantics { contentDescription = homeDescription } else Modifier),
                        )
                        if (segment.isSession) {
                            JTag(
                                text = stringResource(R.string.files_nav_session),
                                status = Status.Working,
                                modifier = Modifier.testTag("files-session-badge"),
                            )
                        }
                    }
                }
                if (!writable && state.directory != null) {
                    item(key = "read-only") {
                        JChip(
                            text = stringResource(R.string.files_nav_read_only),
                            icon = PersonaIcons.locked,
                            muted = true,
                            modifier = Modifier.testTag("files-readonly-badge"),
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(Tokens.Space.xs))
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JSearchField(
                query = findQuery,
                onQueryChange = onFindQueryChange,
                placeholder = stringResource(R.string.files_find_in, folderLabel),
                modifier = Modifier.weight(1f).testTag("files-find-field"),
            )
            if (createActions.isNotEmpty()) {
                Box {
                    JIconButton(
                        icon = PersonaIcons.add,
                        contentDescription = stringResource(R.string.files_new),
                        onClick = {
                            if (createActions.size == 1) onSingleCreate() else onCreateMenuChange(true)
                        },
                        modifier = Modifier.testTag("files-new-action"),
                    )
                    JMenu(createMenuOpen, { onCreateMenuChange(false) }, createActions)
                }
            }
            if (hasFolderActions) {
                JIconButton(
                    icon = PersonaIcons.more,
                    contentDescription = stringResource(R.string.files_options),
                    onClick = onOpenFolderActions,
                    modifier = Modifier.testTag("files-folder-more"),
                )
            }
        }
    }
}
