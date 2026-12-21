package persona.android.di

import java.lang.reflect.Modifier
import java.lang.reflect.Proxy
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelProfileSaveInput
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.generated.ModelDirectionPinRequest
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideScope
import persona.core.contracts.generated.ModelOverrideScopeKind
import persona.core.contracts.generated.ModelOverrideUndoReceipt
import persona.core.contracts.generated.ModelSwitchAllRequest

/**
 * The production binding must forward every [ModelConfiguration] method. Most have an Unsupported or null default, so a
 * method the binding leaves out still compiles and the shipped app quietly loses it, while fakes in feature tests pass:
 * that is how Switch all models never showed on a phone (#30205).
 */
class ForwardingModelConfigurationTest {
    private class Reached(val method: String) : RuntimeException(method)

    /** Answers every call by naming the method it reached; the binding's own default would answer differently. */
    private val delegate = Proxy.newProxyInstance(
        ModelConfiguration::class.java.classLoader, arrayOf(ModelConfiguration::class.java),
    ) { _, method, _ -> throw Reached(method.name.jvmBase()) } as ModelConfiguration

    private val binding = ForwardingModelConfiguration { delegate }

    private val calls: Map<String, suspend ModelConfiguration.() -> Unit> = mapOf(
        "catalog" to { catalog() },
        "inheritanceCatalog" to { inheritanceCatalog() },
        "purpose" to { purpose("assistant") },
        "save" to { save(ModelPurpose(id = "assistant"), ModelConfigurationDraft()) },
        "providerModels" to { providerModels("claude", refresh = true, machine = "m") },
        "profiles" to { profiles() },
        "applyProfile" to { applyProfile("p") },
        "rollbackProfile" to { rollbackProfile() },
        "saveProfile" to { saveProfile("p", ModelProfileSaveInput(revision = 1, name = "p")) },
        "deactivateProfile" to { deactivateProfile() },
        "deleteProfile" to { deleteProfile("p", 1) },
        "clearProfiles" to { clearProfiles(1) },
        "switchSources" to { switchSources() },
        "switchAll" to { switchAll(ModelSwitchAllRequest(provider = "claude", dryRun = true, expectedRevision = "r1")) },
        "resetOverrides" to { resetOverrides(ModelOverrideResetRequest(ModelOverrideScope(ModelOverrideScopeKind.All), "r1", dryRun = true)) },
        "restoreOverrides" to { restoreOverrides(ModelOverrideUndoReceipt("receipt")) },
        "directionPins" to { directionPins() },
        "putDirectionPin" to { putDirectionPin("lead", ModelDirectionPinRequest(provider = "launcher.claude")) },
        "deleteDirectionPin" to { deleteDirectionPin("lead") },
        "conversationPicks" to { conversationPicks() },
        "followAcrossAgents" to { followAcrossAgents() },
        "setFollowAcrossAgents" to { setFollowAcrossAgents(true) },
    )

    @Test fun everyCallReachesTheConnectionsClient() = runBlocking {
        for ((name, call) in calls) {
            try {
                binding.call()
                fail("$name answered from the interface's default instead of reaching the connection's client")
            } catch (reached: Reached) {
                assertEquals(name, reached.method)
            } catch (other: Exception) {
                fail("$name answered from the interface's default instead of reaching the connection's client: $other")
            }
        }
    }

    /** A method added to the interface fails here until the binding forwards it and this test calls it. */
    @Test fun theTestCoversEveryMethodOfTheInterface() {
        val methods = ModelConfiguration::class.java.declaredMethods
            .filter { !it.isSynthetic && !Modifier.isStatic(it.modifiers) && '$' !in it.name }
            .map { it.name.jvmBase() }
            .filter { it != "forManager" } // wraps this binding itself; it never reaches the connection's client
            .toSortedSet()
        assertEquals(methods, calls.keys.toSortedSet())
    }

    // A function that takes a value class has a mangled JVM name such as restoreOverrides-x7Kd2.
    private fun String.jvmBase() = substringBefore('-')
}
