package persona.android.di

import java.lang.reflect.Method
import java.lang.reflect.Modifier
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantConversations
import persona.core.contracts.api.ExtensionManagement

/**
 * Reflection-based full-override guards for production forwarding facades in [MachineManagementModule] and
 * [InboxDataOwner]. Interfaces with default implementations still compile when a facade omits an override, causing the
 * shipped app to silently fall back to `UnsupportedOperationException` or placeholder values.
 */
class ProductionDecoratorForwardingGuardTest {
    @Test fun extensionManagementFacadeOverridesEveryMethodInHierarchy() {
        assertOverridesEveryInterfaceMethod(
            wrapperClassName = "persona.android.di.MachineManagementModule\$extensions\$1",
            contract = ExtensionManagement::class.java,
        )
    }

    @Test fun inboxFacadeOverridesEveryMethodInHierarchy() {
        assertOverridesEveryInterfaceMethod(
            wrapperClassName = "persona.android.di.InboxDataOwner\$inbox\$1",
            contract = persona.feature.inbox.InboxRepository::class.java,
        )
    }

    @Test fun assistantConversationsFacadeOverridesEveryMethodInHierarchy() {
        assertOverridesEveryInterfaceMethod(
            wrapperClassName = "persona.android.di.InboxDataOwner\$assistant\$1",
            contract = AssistantConversations::class.java,
        )
    }

    private fun assertOverridesEveryInterfaceMethod(wrapperClassName: String, contract: Class<*>) {
        val wrapper = Class.forName(wrapperClassName)
        assertTrue("$wrapperClassName must implement ${contract.name}", contract.isAssignableFrom(wrapper))
        val required = allInterfaceMethods(contract).map { it.signature() }.toSortedSet()
        val declared = wrapper.declaredMethods
            .filter { !it.isSynthetic && !Modifier.isStatic(it.modifiers) && '$' !in it.name }
            .map { it.signature() }
            .toSet()
        val missing = required - declared
        assertEquals(
            "$wrapperClassName must explicitly override every ${contract.simpleName} method",
            emptySet<String>(),
            missing,
        )
    }

    private fun allInterfaceMethods(root: Class<*>): Set<Method> {
        val visited = LinkedHashSet<Class<*>>()
        val methods = LinkedHashSet<Method>()
        fun visit(type: Class<*>) {
            if (!visited.add(type)) return
            type.declaredMethods
                .filter { !it.isSynthetic && !Modifier.isStatic(it.modifiers) && '$' !in it.name }
                .forEach(methods::add)
            type.interfaces.forEach(::visit)
        }
        visit(root)
        return methods
    }

    private fun Method.signature(): String =
        "$name(${parameterTypes.joinToString(",") { it.name }})"
}
