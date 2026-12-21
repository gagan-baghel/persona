package persona.feature.settings

import android.app.Application
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.yield
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.addJsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionItems
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.HubLauncher
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.ModelEffortOption

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class ExtensionModelFieldsTest {
    private val res get() = ApplicationProvider.getApplicationContext<Application>().resources

    private val fixedCatalog = LauncherModels(
        agent = "claude",
        modelPolicy = "fixed",
        models = listOf(
            AgentModel(id = "default", name = "Default", resolved = "synth-alpha", isDefault = true),
            AgentModel(id = "synth-alpha", name = "Synth Alpha", efforts = listOf("low", "high"), defaultEffort = "high"),
            AgentModel(id = "synth-beta", name = "Synth Beta", efforts = listOf("medium")),
            AgentModel(id = "synth-no-effort", name = "Synth Plain"),
            AgentModel(id = "remembered-custom", name = "Custom", custom = true),
        ),
    )

    private val passthroughCatalog = LauncherModels(
        agent = "claude",
        modelPolicy = "passthrough",
        models = listOf(
            AgentModel(id = "synth-rec", name = "Synth Rec", efforts = listOf("low", "medium", "high", "max")),
        ),
    )

    private val rowFields = listOf(
        ExtensionField(name = "prefix", type = "string", required = true),
        ExtensionField(name = "launcher", type = "string", format = "launcher"),
        ExtensionField(name = "model", type = "string", format = "model", launcherField = "launcher", machineField = "machine"),
        ExtensionField(name = "effort", type = "string", format = "effort", modelField = "model"),
        ExtensionField(name = "machine", type = "string", format = "machine"),
    )

    private val defaultAlias = buildJsonObject {
        put("prefix", "/alpha")
        put("launcher", "synth-fixed")
        put("model", "synth-alpha")
        put("effort", "high")
    }

    private val aliasesField = ExtensionField(
        name = "aliases",
        type = "array",
        maxItems = 32,
        uniqueItems = true,
        default = buildJsonArray { add(defaultAlias) },
        items = ExtensionItems(type = "object", fields = rowFields),
    )

    private fun routerDetail(config: JsonObject = JsonObject(emptyMap())) = ExtensionDetail(
        extension = HubExtension("example-router", "Router", "connectors", "running", enabled = true),
        form = listOf(aliasesField),
        config = config,
    )

    @Test fun plainObjectListPreservesExplicitEmptyArrayAndRestoresDefaults() = runBlocking {
        assertTrue(aliasesField.isObjectList)
        assertFalse(aliasesField.isEntryList)
        assertTrue(aliasesField.hasNonEmptyDefaultList)

        val keep = ExtensionDraft.keepEmptyArrayFields(listOf(aliasesField))
        assertTrue("aliases" in keep)
        assertEquals(
            buildJsonObject { putJsonArray("aliases") {} },
            ExtensionDraft.compact(buildJsonObject { putJsonArray("aliases") {} }, keep),
        )
        assertEquals(
            buildJsonObject {
                putJsonArray("aliases") {
                    addJsonObject {
                        put("prefix", "/x")
                        put("launcher", "synth-fixed")
                    }
                }
            },
            ExtensionDraft.compact(
                buildJsonObject {
                    putJsonArray("aliases") {
                        addJsonObject {
                            put("prefix", "/x")
                            put("launcher", "synth-fixed")
                            put("model", "")
                        }
                    }
                },
                keep,
            ),
        )

        // Default items shown when unset; explicit [] shown as empty list.
        assertEquals(listOf(defaultAlias), ExtensionDraft.objectListItems(JsonObject(emptyMap()), listOf("aliases"), aliasesField))
        assertEquals(
            emptyList<JsonObject>(),
            ExtensionDraft.objectListItems(buildJsonObject { putJsonArray("aliases") {} }, listOf("aliases"), aliasesField),
        )

        val savedConfigs = mutableListOf<JsonObject>()
        var current = routerDetail()
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = current
            override suspend fun setConfig(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                savedConfigs += config
                current = current.copy(config = config)
                return current
            }
        }
        val model = ExtensionModel(api, "example-router", res)
        model.load()
        assertFalse(model.state.value.dirty)

        // Removing the single default row marks dirty and saves explicit [].
        val defaultKey = model.state.value.entryKeys["aliases"]!!.single()
        model.removeObjectListItemByKey("aliases", defaultKey)
        assertTrue(model.state.value.dirty)
        assertEquals(JsonArray(emptyList()), model.state.value.value(listOf("aliases")))
        assertTrue(model.save())
        assertEquals(buildJsonObject { putJsonArray("aliases") {} }, savedConfigs.last())

        // Restoring defaults omits the key on save and restores default rows.
        model.restoreObjectListDefaults("aliases")
        assertTrue(model.state.value.dirty)
        assertNull(model.state.value.value(listOf("aliases")))
        assertEquals(listOf(defaultAlias), ExtensionDraft.objectListItems(model.state.value.draft, listOf("aliases"), aliasesField))
        assertTrue(model.save())
        assertEquals(JsonObject(emptyMap()), savedConfigs.last())
    }

    @Test fun modelChoicesLabelsPolicyFallbacksAndWarnings() {
        assertEquals("Synth Alpha (synth-alpha)", ExtensionModelFields.formatModelChoiceLabel(AgentModel("synth-alpha", "Synth Alpha")))
        assertEquals("Synth Alpha (synth-alpha)", ExtensionModelFields.formatModelChoiceLabel(AgentModel("synth-alpha", "synth-alpha")))

        // Excludes custom and synthetic "default" entries.
        val choices = ExtensionModelFields.modelCatalogChoices(fixedCatalog)
        assertEquals(listOf("synth-alpha", "synth-beta", "synth-no-effort"), choices.map { it.id })

        // Legacy hub without model_policy falls back to fixed for locked or non-typed-model agents, passthrough otherwise.
        assertTrue(ExtensionModelFields.isFixedModelPolicy(LauncherModels(agent = "claude", locked = "Pinned")))
        assertTrue(ExtensionModelFields.isFixedModelPolicy(LauncherModels(agent = "traex")))
        assertFalse(ExtensionModelFields.isFixedModelPolicy(LauncherModels(agent = "claude")))
        assertFalse(ExtensionModelFields.isFixedModelPolicy(LauncherModels(agent = "codex")))

        val launchers = listOf(HubLauncher("synth-fixed"), HubLauncher("synth-pass"))
        val badFixed = ExtensionModelFields.modelFieldState(
            res = res,
            launcher = "synth-fixed",
            model = "synth-unlisted",
            launchers = launchers,
            entry = ModelCatalogEntry(catalog = fixedCatalog),
        )
        assertEquals(ExtensionModelPolicy.Fixed, badFixed.policy)
        assertNull(badFixed.matched)
        assertNotNull(badFixed.warning)
        assertTrue(badFixed.warning!!.contains("synth-unlisted"))

        val okPass = ExtensionModelFields.modelFieldState(
            res = res,
            launcher = "synth-pass",
            model = "synth-custom-id",
            launchers = launchers,
            entry = ModelCatalogEntry(catalog = passthroughCatalog),
        )
        assertEquals(ExtensionModelPolicy.Passthrough, okPass.policy)
        assertNull(okPass.warning)

        val missingLauncher = ExtensionModelFields.modelFieldState(
            res = res,
            launcher = "ghost-launcher",
            model = "synth-alpha",
            launchers = launchers,
            entry = null,
        )
        assertNotNull(missingLauncher.warning)
        assertTrue(missingLauncher.warning!!.contains("ghost-launcher"))

        val noLauncher = ExtensionModelFields.modelFieldState(
            res = res,
            launcher = "",
            model = "synth-alpha",
            launchers = launchers,
            entry = null,
        )
        assertNotNull(noLauncher.warning)

        val loadFailed = ExtensionModelFields.modelFieldState(
            res = res,
            launcher = "synth-fixed",
            model = "synth-alpha",
            launchers = launchers,
            entry = ModelCatalogEntry(catalog = null, loading = false, error = "timeout"),
        )
        assertNotNull(loadFailed.warning)
        assertTrue(loadFailed.warning!!.contains("synth-fixed"))
    }

    @Test fun effortStateScopesToSelectedOrDefaultModelAndPassthroughRuntime() {
        val ok = ExtensionModelFields.effortFieldState(
            res, "synth-fixed", "synth-beta", "medium", ModelCatalogEntry(catalog = fixedCatalog),
        )
        assertEquals(listOf("medium"), ok.supported)
        assertNull(ok.warning)

        val unsupported = ExtensionModelFields.effortFieldState(
            res, "synth-fixed", "synth-beta", "high", ModelCatalogEntry(catalog = fixedCatalog),
        )
        assertNotNull(unsupported.warning)
        assertTrue(unsupported.warning!!.contains("High"))

        val noLevels = ExtensionModelFields.effortFieldState(
            res, "synth-fixed", "synth-no-effort", "low", ModelCatalogEntry(catalog = fixedCatalog),
        )
        assertEquals(emptyList<String>(), noLevels.supported)
        assertNotNull(noLevels.warning)

        // Empty model resolves launcher's default model ("default" -> resolved "synth-alpha").
        val fromDefault = ExtensionModelFields.effortFieldState(
            res, "synth-fixed", "", "", ModelCatalogEntry(catalog = fixedCatalog),
        )
        assertEquals(listOf("low", "high"), fromDefault.supported)
        assertEquals("high", fromDefault.defaultEffort)

        // Passthrough custom model offers standard runtime effort levels.
        val passCustom = ExtensionModelFields.effortFieldState(
            res, "synth-pass", "my-custom-model", "max", ModelCatalogEntry(catalog = passthroughCatalog),
        )
        assertEquals(listOf("low", "medium", "high", "xhigh", "max"), passCustom.supported)
        assertNull(passCustom.warning)

        // Server-supplied effort_options take precedence verbatim.
        val withOptions = LauncherModels(
            agent = "codex",
            modelPolicy = "fixed",
            models = listOf(
                AgentModel(
                    id = "gpt-5",
                    name = "GPT-5",
                    efforts = listOf("low", "high"),
                    effortOptions = listOf(ModelEffortOption("minimal"), ModelEffortOption("xhigh")),
                ),
            ),
        )
        val optState = ExtensionModelFields.effortFieldState(
            res, "codex", "gpt-5", "minimal", ModelCatalogEntry(catalog = withOptions),
        )
        assertEquals(listOf("minimal", "xhigh"), optState.supported)
        assertNull(optState.warning)
    }

    @Test fun deduplicatesCatalogFetchesAndAppliesDeferredAndImmediateCascades() = runBlocking {
        val refs = ExtensionModelFields.referencedModelCatalogs(listOf(aliasesField), JsonObject(emptyMap()))
        assertEquals(listOf(ModelCatalogRef("\u0000synth-fixed", "synth-fixed", "")), refs)

        val initialConfig = buildJsonObject {
            putJsonArray("aliases") {
                addJsonObject {
                    put("prefix", "/a")
                    put("launcher", "synth-pass")
                    put("model", "synth-rec")
                    put("effort", "max")
                }
                addJsonObject {
                    put("prefix", "/b")
                    put("launcher", "synth-pass")
                    put("model", "synth-rec")
                    put("effort", "high")
                }
            }
        }
        val fixedGate = CompletableDeferred<LauncherModels?>()
        val fetched = mutableListOf<Pair<String, String?>>()
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = routerDetail(initialConfig)
        }
        val model = ExtensionModel(api, "example-router", res, fetchModelCatalog = { launcher, machine ->
            fetched += launcher to machine
            when (launcher) {
                "synth-pass" -> passthroughCatalog
                "synth-fixed" -> fixedGate.await()
                else -> null
            }
        })
        model.load()

        // Two rows share (synth-pass, null) -> single deduplicated fetch.
        val dedupedRefs = ExtensionModelFields.referencedModelCatalogs(model.state.value.detail!!.form, model.state.value.draft)
        assertEquals(1, dedupedRefs.size)
        model.ensureModelCatalog("synth-pass", null)
        model.ensureModelCatalog("synth-pass", "")
        assertEquals(listOf("synth-pass" to null), fetched)

        // Interactive launcher switch on row 0 from synth-pass to synth-fixed defers cascade until catalog loads.
        model.editLauncher(listOf("aliases", "0", "launcher"), "synth-fixed", rowFields, aliasesField)
        assertEquals(JsonPrimitive("synth-fixed"), model.state.value.value(listOf("aliases", "0", "launcher")))
        // Still intact while catalog hasn't loaded yet.
        assertEquals(JsonPrimitive("synth-rec"), model.state.value.value(listOf("aliases", "0", "model")))

        val loadJob = async { model.ensureModelCatalog("synth-fixed", null) }
        fixedGate.complete(fixedCatalog)
        loadJob.await()

        // Deferred cascade cleared inapplicable model ("synth-rec") and effort ("max") on row 0; row 1 untouched.
        assertNull(model.state.value.value(listOf("aliases", "0", "model")))
        assertNull(model.state.value.value(listOf("aliases", "0", "effort")))
        assertEquals(JsonPrimitive("synth-rec"), model.state.value.value(listOf("aliases", "1", "model")))
        assertEquals(JsonPrimitive("high"), model.state.value.value(listOf("aliases", "1", "effort")))

        // Interactive model switch on row 0 from synth-alpha (effort high) to synth-beta (only medium) clears effort.
        model.editModel(listOf("aliases", "0", "model"), "synth-alpha", rowFields, aliasesField)
        model.edit(listOf("aliases", "0", "effort"), JsonPrimitive("high"))
        model.editModel(listOf("aliases", "0", "model"), "synth-beta", rowFields, aliasesField)
        assertEquals(JsonPrimitive("synth-beta"), model.state.value.value(listOf("aliases", "0", "model")))
        assertNull(model.state.value.value(listOf("aliases", "0", "effort")))

        // Clearing launcher immediately clears sibling model and effort.
        model.edit(listOf("aliases", "0", "effort"), JsonPrimitive("medium"))
        model.editLauncher(listOf("aliases", "0", "launcher"), "", rowFields, aliasesField)
        assertNull(model.state.value.value(listOf("aliases", "0", "launcher")))
        assertNull(model.state.value.value(listOf("aliases", "0", "model")))
        assertNull(model.state.value.value(listOf("aliases", "0", "effort")))
    }

    @Test fun removingPrecedingRowDropsPendingLauncherCascadeForShiftedRow() = runBlocking {
        val aliasesField = ExtensionField(
            name = "aliases",
            type = "array",
            default = buildJsonArray {
                addJsonObject {
                    put("prefix", "/default")
                    put("launcher", "synth-fixed")
                    put("model", "saved-default-unlisted")
                    put("effort", "max")
                }
            },
            items = ExtensionItems(type = "object", fields = rowFields),
        )
        val detail = ExtensionDetail(
            extension = HubExtension("ext-shift", "Shift Test", "process", "running", enabled = true),
            form = listOf(aliasesField),
            config = buildJsonObject {
                putJsonArray("aliases") {
                    addJsonObject {
                        put("prefix", "/r0")
                        put("launcher", "synth-pass")
                        put("model", "synth-rec")
                        put("effort", "max")
                    }
                    addJsonObject {
                        put("prefix", "/r1")
                        put("launcher", "synth-fixed")
                        put("model", "saved-unlisted")
                        put("effort", "max")
                    }
                }
            },
        )
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = detail
        }
        val fixedGate = CompletableDeferred<LauncherModels?>()
        val model = ExtensionModel(api, "ext-shift", res, fetchModelCatalog = { launcher, _ ->
            if (launcher == "synth-fixed") fixedGate.await() else passthroughCatalog
        })
        model.load()

        // Switch row 0 to synth-fixed, start its catalog fetch, then delete row 0 while in flight so row 1 shifts to index 0.
        model.editLauncher(listOf("aliases", "0", "launcher"), "synth-fixed", rowFields, aliasesField)
        val loadJob = async { model.ensureModelCatalog("synth-fixed", null) }
        yield()
        val row0Key = model.state.value.entryKeys["aliases"]!!.first()
        model.removeObjectListItemByKey("aliases", row0Key)

        // Once the in-flight catalog completes, the shifted row (/r1) must NOT be cleared by the stale index-0 cascade.
        fixedGate.complete(fixedCatalog)
        loadJob.await()

        assertEquals(JsonPrimitive("/r1"), model.state.value.value(listOf("aliases", "0", "prefix")))
        assertEquals(JsonPrimitive("synth-fixed"), model.state.value.value(listOf("aliases", "0", "launcher")))
        assertEquals(JsonPrimitive("saved-unlisted"), model.state.value.value(listOf("aliases", "0", "model")))
        assertEquals(JsonPrimitive("max"), model.state.value.value(listOf("aliases", "0", "effort")))

        // Restoring defaults while another catalog fetch is pending also drops stale list cascades.
        val secondGate = CompletableDeferred<LauncherModels?>()
        val model2 = ExtensionModel(api, "ext-shift", res, fetchModelCatalog = { launcher, _ ->
            if (launcher == "synth-fixed") secondGate.await() else passthroughCatalog
        })
        model2.load()
        model2.editLauncher(listOf("aliases", "0", "launcher"), "synth-fixed", rowFields, aliasesField)
        val restoreJob = async { model2.ensureModelCatalog("synth-fixed", null) }
        yield()
        model2.restoreObjectListDefaults("aliases")
        secondGate.complete(fixedCatalog)
        restoreJob.await()

        val restoredRows = ExtensionDraft.objectListItems(model2.state.value.draft, listOf("aliases"), aliasesField)
        assertEquals(1, restoredRows.size)
        assertEquals(JsonPrimitive("saved-default-unlisted"), restoredRows[0]["model"])
        assertEquals(JsonPrimitive("max"), restoredRows[0]["effort"])

        // Reloading detail while a catalog fetch is pending also drops stale pending cascades.
        val thirdGate = CompletableDeferred<LauncherModels?>()
        val reloadedDetail = detail.copy(
            config = buildJsonObject {
                putJsonArray("aliases") {
                    addJsonObject {
                        put("prefix", "/reloaded")
                        put("launcher", "synth-fixed")
                        put("model", "saved-reloaded-unlisted")
                        put("effort", "max")
                    }
                }
            },
        )
        var calls = 0
        val reloadApi = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = if (++calls == 1) detail else reloadedDetail
        }
        val model3 = ExtensionModel(reloadApi, "ext-shift", res, fetchModelCatalog = { launcher, _ ->
            if (launcher == "synth-fixed") thirdGate.await() else passthroughCatalog
        })
        model3.load()
        model3.editLauncher(listOf("aliases", "0", "launcher"), "synth-fixed", rowFields, aliasesField)
        val reloadCatalogJob = async { model3.ensureModelCatalog("synth-fixed", null) }
        yield()
        model3.discardDraftAndUseLatest()
        thirdGate.complete(fixedCatalog)
        reloadCatalogJob.await()

        assertEquals(JsonPrimitive("/reloaded"), model3.state.value.value(listOf("aliases", "0", "prefix")))
        assertEquals(JsonPrimitive("saved-reloaded-unlisted"), model3.state.value.value(listOf("aliases", "0", "model")))
        assertEquals(JsonPrimitive("max"), model3.state.value.value(listOf("aliases", "0", "effort")))
    }
}
