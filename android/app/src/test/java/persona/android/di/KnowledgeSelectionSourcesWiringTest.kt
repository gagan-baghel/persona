package persona.android.di

import java.io.File
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * K2b of #16266: [KnowledgeSelection.sources] has a null default so older test fakes compile, but the production
 * Hilt binding in [MachineManagementModule] is an anonymous delegating wrapper. If that wrapper does not override
 * `sources()`, the default wins and the shipped app never calls `HttpKnowledgeSelection.sources()`: the manager's
 * authoritative advertisement is dead on Android and the picker silently keeps the legacy `history` capability
 * guess (the review finding on PR #22049). The override must forward to the fresh HTTP client, like candidates.
 */
class KnowledgeSelectionSourcesWiringTest {
    @Test fun productionKnowledgeSelectionForwardsSourcesToHttpClient() {
        val module = generateSequence(File(".").canonicalFile) { it.parentFile }
            .map { File(it, "android/app/src/main/java/persona/android/di/MachineManagementModule.kt") }
            .first { it.isFile }
            .readText()
        val facade = module.substringAfter(
            "fun knowledgeSelection(runtime: ConnectionRuntime, application: Application): KnowledgeSelection = object : KnowledgeSelection {",
        ).substringBefore("fun models(runtime: ConnectionRuntime): ModelConfiguration")
        assertTrue(
            "The production KnowledgeSelection provider must override sources() instead of inheriting the null default",
            facade.contains("override suspend fun sources()"),
        )
        assertTrue(
            "…and forward the call to the fresh HttpKnowledgeSelection built from the current connection",
            facade.contains("override suspend fun sources() = api().sources()"),
        )
        // The sibling delegation the fix mirrors must still be present, anchoring the insertion point.
        assertTrue(
            "sources() must sit beside the candidates() delegation to the same api() helper",
            facade.contains("override suspend fun candidates(source: String) = api().candidates(source)") &&
                facade.indexOf("candidates(source: String)") < facade.indexOf("sources()"),
        )
    }
}
