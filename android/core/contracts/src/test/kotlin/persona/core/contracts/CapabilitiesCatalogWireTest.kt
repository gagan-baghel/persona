package persona.core.contracts

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.junit.runners.Parameterized
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityDetail

/**
 * Shared fixture round-trip verification for `spec/fixtures/capabilities-catalog/views.json` (#28870 / #28451):
 * every catalog and detail fixture decodes into the generated Kotlin wire types and serializes back identically.
 */
@RunWith(Parameterized::class)
class CapabilitiesCatalogWireTest(
    private val name: String,
    private val definition: String,
    private val sample: JsonElement,
) {
    companion object {
        @JvmStatic
        @Parameterized.Parameters(name = "{0}")
        fun samples(): List<Array<Any>> {
            val root = File(System.getProperty("persona.repo.root"))
            val files = requireNotNull(File(root, "spec/fixtures/capabilities-catalog").listFiles { f -> f.extension == "json" })
                .sortedBy { it.name }
            require(files.isNotEmpty()) { "Missing capabilities-catalog fixtures" }
            return files.flatMap { file ->
                Json.parseToJsonElement(file.readText()).jsonObject.getValue("cases").jsonArray.flatMap { case ->
                    val c = case.jsonObject
                    val expected = c.getValue("expected").jsonObject
                    val where = "capabilities-catalog/${file.name} ${c.getValue("name").jsonPrimitive.content}"
                    listOf("catalog" to "CapabilityCatalog", "detail" to "CapabilityDetail")
                        .mapNotNull { (key, def) -> expected[key]?.let { arrayOf<Any>("$where $def", def, it) } }
                }
            }
        }

        private val codec = Json { encodeDefaults = true; explicitNulls = false }
    }

    @Test
    fun writesTheSampleBack() {
        val written = when (definition) {
            "CapabilityCatalog" -> codec.encodeToJsonElement(codec.decodeFromJsonElement<CapabilityCatalog>(sample))
            "CapabilityDetail" -> codec.encodeToJsonElement(codec.decodeFromJsonElement<CapabilityDetail>(sample))
            else -> error("Unregistered definition: $definition")
        }
        assertEquals(name, sample, written)
    }
}
