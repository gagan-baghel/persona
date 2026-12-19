package persona.core.designsystem

import androidx.compose.ui.graphics.Color

/**
 * Built-in sidebar page icon colors under [SidebarIconMode.Colored] (#10822), aligned 1:1 with
 * `web/src/lib/sidebar-icons.ts` and `docs/design/DESIGN_SYSTEM.md` ("Sidebar icon colors").
 *
 * All colors reuse the existing [JHue] named palette ([PersonaPalette.hue]) with no extra hardcoded
 * values. Red is intentionally omitted from built-in pages so built-in pages never read as error
 * states (extensions may still request `"red"` via `nav_page.icon_color`); `"starred"` and
 * `"terminal"` remain neutral.
 */
object SidebarIconColors {
    val builtinPageHues: Map<String, JHue> = mapOf(
        "home" to JHue.Amber,
        "inbox" to JHue.Orange,
        "health" to JHue.Pink,
        "messages" to JHue.Green,
        "workspace-board" to JHue.Yellow,
        "tasks" to JHue.Pink,
        "todos" to JHue.Blue,
        "routines" to JHue.Purple,
        "kb" to JHue.Indigo,
        "machines" to JHue.Teal,
        "settings" to JHue.Gray,
    )

    /** Named hue for built-in canonical sidebar key [pageKey], or null when unmapped (e.g. `starred`, `terminal`). */
    fun builtinHue(pageKey: String): JHue? = builtinPageHues[pageKey]

    /** Resolves the named hue for a sidebar page entry: extension [extensionIconHue] first, then built-in key mapping. */
    fun resolveHue(pageKey: String, extensionIconHue: JHue? = null): JHue? =
        extensionIconHue ?: builtinHue(pageKey)

    /**
     * Resolves the icon tint for a sidebar page row:
     * - [SidebarIconMode.Monochrome]: always null (caller draws its exact default neutral ink, pixel-unchanged).
     * - [selected] == true: always null (the open/selected row keeps its existing selected ink rule).
     * - [SidebarIconMode.Colored] and unselected: returns [palette]'s named [JHue] dot color, or null when unmapped.
     */
    fun iconTint(
        palette: PersonaPalette,
        mode: SidebarIconMode,
        hue: JHue?,
        selected: Boolean,
    ): Color? = when {
        mode != SidebarIconMode.Colored -> null
        selected -> null
        hue == null -> null
        else -> palette.hue(hue).dot
    }
}
