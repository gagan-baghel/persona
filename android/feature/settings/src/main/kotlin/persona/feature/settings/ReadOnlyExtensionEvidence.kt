package persona.feature.settings

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewItem
import persona.core.designsystem.PersonaTheme

private val EvidenceHandle = ExtensionViewHandle(press = { _, _ -> }, edit = { _, _ -> }, choose = {}, open = {})

private val EvidenceItems = setOf(
    "text", "metric", "progress", "chart", "stat_grid", "table", "loading",
    "header", "markdown", "cell_strip", "matrix_grid", "diagram", "formula",
)

/** Project question evidence to display components before it reaches the shared renderer. */
internal fun readOnlyEvidenceView(view: ExtensionView): ExtensionView = ExtensionView(
    title = view.title,
    sections = view.sections.map { section ->
        section.copy(more = null, link = null, items = section.items.mapNotNull { item ->
            when (item.type) {
                in EvidenceItems -> item.copy(action = null)
                "row" -> item.copy(action = null, actions = null, control = null, avatar = null, thumbnail = null)
                "empty" -> item.copy(button = null)
                "breadcrumb" -> item.copy(crumbs = item.crumbs?.map { it.copy(action = null) })
                "code" -> item.copy(load = null)
                "image" -> ExtensionViewItem("text", text = listOfNotNull(item.alt, item.caption).joinToString("\n"), visible = item.visible)
                "grid", "carousel" -> item.copy(tiles = item.tiles?.map {
                    it.copy(action = null, actions = null, control = null, image = null)
                })
                "graph" -> item.takeIf { ExtensionGraphLayout.hasValidTopology(it.nodes.orEmpty(), it.edges.orEmpty(), it.layout) }
                    ?.let { graph -> graph.copy(nodes = graph.nodes?.map { it.copy(action = null, links = null) }) }
                else -> null
            }
        })
    },
)

/** Renders inline evidence without an extension session, bound controls, or navigation. */
@Composable
fun ReadOnlyExtensionEvidence(view: ExtensionView, fallback: String, modifier: Modifier = Modifier) {
    val display = remember(view) { ExtensionViewState(view = readOnlyEvidenceView(view)) }
    val hasEvidence = remember(display) {
        display.view?.sections.orEmpty().any { section ->
            display.isVisible(section.visible) && display.visibleItems(section).any(ExtensionViewText::drawable)
        }
    }
    if (!hasEvidence) {
        Text(fallback, modifier, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        return
    }
    CompositionLocalProvider(
        LocalExtensionEvidence provides true,
        LocalReactiveViewModel provides ReactiveViewModelState(interactive = false),
    ) {
        ExtensionViewColumn(display, EvidenceHandle, modifier)
    }
}
