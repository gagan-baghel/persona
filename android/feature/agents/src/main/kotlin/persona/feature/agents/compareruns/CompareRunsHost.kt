package persona.feature.agents.compareruns

import androidx.compose.runtime.staticCompositionLocalOf
import persona.core.contracts.api.SessionFiles

/** Hub-scoped Compare Runs bindings provided by the app shell outside `PersonaShell`. */
class CompareRunsHostBindings(
    val store: CompareRunsStore,
    val runner: CompareRunsRunner?,
    val files: SessionFiles?,
    val reviewsSupported: Boolean,
)

val LocalCompareRunsHost = staticCompositionLocalOf<CompareRunsHostBindings?> { null }

val LocalCompareRunsOpen = staticCompositionLocalOf<((String) -> Unit)?> { null }
