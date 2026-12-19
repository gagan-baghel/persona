package persona.feature.terminal

import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalAddress
import persona.core.navigation.PendingPaste
import java.util.Locale

// Pure safety rules for consuming a chat's PendingPaste on the Home Terminal screen
// (aligned 1:1 with Web PR #24780: web/src/lib/put-in-terminal.ts pasteStep & web/src/views/terminal/pending-paste.ts).
// Tested directly without Android dependencies.

/** Shells whose line editor handles bracketed paste as a single edit by default (zsh 5.1+, fish 2.3+). */
internal val BRACKETED_PASTE_SHELLS: Set<String> = setOf("zsh", "fish")

internal enum class PendingPasteControl {
    Watching,
    Starting,
    Active,
    Busy,
    Declined,
    Fitted,
}

internal data class PendingPasteFacts(
    /** The terminal accepts typed input now (online and driving/fitted). */
    val typing: Boolean,
    /** The transport can wrap multi-line text in bracketed-paste sequences (stream active). */
    val canBracketedPaste: Boolean,
    /** User/page wants to drive this terminal (not read-only). */
    val wantsDrive: Boolean,
    val control: PendingPasteControl,
    /** The computer's latest listing names this pane. */
    val listed: Boolean,
    /** Active agent kind or foreground program reported by the host (blank/null when unknown). */
    val foreground: String?,
    val lines: Int,
    /** True when this tap opened a brand-new tab (`reuse = false`). */
    val fresh: Boolean,
)

internal sealed interface PendingPasteCopyReason {
    data object Busy : PendingPasteCopyReason
    data object Watching : PendingPasteCopyReason
    data class Program(val program: String) : PendingPasteCopyReason
    data object Lines : PendingPasteCopyReason
}

internal sealed interface PendingPasteStep {
    data object Wait : PendingPasteStep
    data object Paste : PendingPasteStep
    data class Copy(val reason: PendingPasteCopyReason) : PendingPasteStep
}

/**
 * Decides whether the terminal screen may type [facts] into the shell right now, must wait for readiness/listing,
 * or must fall back to copying to clipboard:
 * - Never types when another device drives the pane ([PendingPasteControl.Busy]) or when watching/declined.
 * - Never types into a running Agent or any non-shell foreground program.
 * - Multi-line commands only enter zsh or fish over a bracketed-paste-capable stream.
 * - Unknown/empty foreground is only trusted for a single-line command in a brand-new tab opened by this tap.
 */
internal fun evaluatePendingPaste(facts: PendingPasteFacts): PendingPasteStep {
    if (facts.control == PendingPasteControl.Busy) {
        return PendingPasteStep.Copy(PendingPasteCopyReason.Busy)
    }
    if (facts.control == PendingPasteControl.Declined || !facts.wantsDrive) {
        return PendingPasteStep.Copy(PendingPasteCopyReason.Watching)
    }
    if (!facts.listed) return PendingPasteStep.Wait
    val program = foregroundProgramName(facts.foreground).lowercase(Locale.ROOT)
    if (program.isNotEmpty() && program !in PLAIN_SHELL_PROGRAMS) {
        return PendingPasteStep.Copy(PendingPasteCopyReason.Program(program))
    }
    if (program.isEmpty() && (!facts.fresh || facts.lines > 1)) {
        return PendingPasteStep.Wait
    }
    if (facts.lines > 1 && (program !in BRACKETED_PASTE_SHELLS || !facts.canBracketedPaste)) {
        return PendingPasteStep.Copy(PendingPasteCopyReason.Lines)
    }
    return if (facts.typing) PendingPasteStep.Paste else PendingPasteStep.Wait
}

internal enum class PendingPasteMissedReason { Gone, Offline, Unreachable }

/**
 * Determines whether [resolution] proves the target terminal of [pending] will not be shown, so the command
 * should immediately fall back to clipboard copy instead of waiting for the 15s timeout.
 */
internal fun missedPendingPaste(
    resolution: HomeTerminalResolution,
    pending: PendingPaste,
): PendingPasteMissedReason? = when (resolution) {
    HomeTerminalResolution.Reading,
    is HomeTerminalResolution.Loading,
    is HomeTerminalResolution.Create,
    -> null
    is HomeTerminalResolution.Show ->
        if (resolution.machineId == pending.machineId && resolution.terminalId == pending.terminalId) null
        else PendingPasteMissedReason.Gone
    is HomeTerminalResolution.Closed -> PendingPasteMissedReason.Gone
    is HomeTerminalResolution.Offline -> PendingPasteMissedReason.Offline
    HomeTerminalResolution.HubOutdated,
    HomeTerminalResolution.NoComputers,
    HomeTerminalResolution.NoneOnline,
    HomeTerminalResolution.NoneCapable,
    is HomeTerminalResolution.Pick,
    is HomeTerminalResolution.Unknown,
    is HomeTerminalResolution.ReadError,
    is HomeTerminalResolution.Unsupported,
    -> PendingPasteMissedReason.Unreachable
}

/** Finds [terminalId] across all hosts in [response], matching `pane:<pane>` or bare pane id. */
internal fun findListedPane(response: PanesResponse?, terminalId: String): PaneItem? {
    for (host in response?.hosts.orEmpty()) {
        for (pane in host.panes) {
            val id = pane.terminal.ifEmpty { TerminalAddress.PREFIX + pane.pane }
            if (id == terminalId) return pane
        }
    }
    return null
}

/**
 * Effective foreground program of [pane] for paste safety: if an Agent started in that pane meanwhile, the Agent
 * is in front of the shell and must block pasting.
 */
internal fun effectivePasteForeground(pane: PaneItem?): String? =
    pane?.agent?.takeIf(String::isNotBlank) ?: pane?.foreground

internal fun pendingPasteControlOf(state: TerminalUiState): PendingPasteControl = when (state.control) {
    TerminalControl.Active -> PendingPasteControl.Active
    TerminalControl.Starting -> PendingPasteControl.Starting
    TerminalControl.Busy -> PendingPasteControl.Busy
    TerminalControl.Fitted -> PendingPasteControl.Fitted
    TerminalControl.Watching -> if (state.note == TerminalNote.TakenOver || state.note == TerminalNote.Unsupported) {
        PendingPasteControl.Declined
    } else {
        PendingPasteControl.Watching
    }
}

private val PASTE_UNSAFE_CONTROLS = Regex("[\\u0000-\\u0008\\u000b-\\u001f\\u007f-\\u009f]")

/** Defensive last-mile sanitization before typing: strips unsafe controls and any trailing CR/LF so Enter is never sent. */
internal fun sanitizeCommandForTerminalPaste(raw: String, multiline: Boolean): String {
    val normalized = raw
        .replace("\r\n", "\n")
        .replace('\r', '\n')
        .replace(PASTE_UNSAFE_CONTROLS, "")
        .trimEnd('\n', '\r')
    if (normalized.isEmpty()) return ""
    return if (multiline) normalized else normalized.replace('\t', ' ')
}

/** Result of sanitizing manual clipboard text for terminal paste using the same rules as [sanitizeCommandForTerminalPaste]. */
internal data class TerminalClipboardPaste(
    val sanitized: String,
    val lineCount: Int,
    val strippedControlChars: Boolean,
    val hadTrailingNewline: Boolean,
) {
    val isMultiline: Boolean get() = lineCount > 1
}

/**
 * Prepares raw clipboard text for terminal pasting: normalizes line endings, strips unsafe C0/C1/ESC control
 * characters and trailing newlines so an accidental Enter is never injected, and reports whether anything was stripped.
 * Returns null when nothing safe remains to paste.
 */
internal fun prepareClipboardPaste(raw: String): TerminalClipboardPaste? {
    if (raw.isEmpty()) return null
    val normalized = raw.replace("\r\n", "\n").replace('\r', '\n')
    val strippedControls = PASTE_UNSAFE_CONTROLS.containsMatchIn(normalized)
    val hadTrailingNewline = normalized.endsWith('\n')
    val withoutControlsAndTrailing = normalized.replace(PASTE_UNSAFE_CONTROLS, "").trimEnd('\n')
    val multiline = withoutControlsAndTrailing.contains('\n')
    val sanitized = sanitizeCommandForTerminalPaste(raw, multiline = multiline)
    if (sanitized.isEmpty()) return null
    val lineCount = sanitized.count { it == '\n' } + 1
    return TerminalClipboardPaste(
        sanitized = sanitized,
        lineCount = lineCount,
        strippedControlChars = strippedControls,
        hadTrailingNewline = hadTrailingNewline,
    )
}
