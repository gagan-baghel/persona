package persona.android.di

import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.api.ExternalSourcesApi

class ExternalSourcesModuleForwardingTest {
    @Test fun routedExternalSourcesApiOverridesEveryDirectionMethod() {
        val routed = Class.forName("persona.android.di.RoutedExternalSourcesApi")
        val methods = listOf(
            "readDirectionDetail",
            "renameDirection",
            "updateDirectionNotes",
            "fileSessionToDirection",
        )
        for (name in methods) {
            val declared = routed.declaredMethods.any { it.name == name }
            assertEquals("RoutedExternalSourcesApi must override $name", true, declared)
        }
        // Also verify interface compatibility
        assertEquals(true, ExternalSourcesApi::class.java.isAssignableFrom(routed))
    }
}
