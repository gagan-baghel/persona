package persona.core.contracts

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.*
import persona.core.contracts.generated.ModelInheritanceCounts
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideResetResult
import persona.core.contracts.generated.ModelOverrideScope
import persona.core.contracts.generated.ModelOverrideScopeKind

class ModelConfigurationScopeTest {
    @Test fun capturedOwnersSurviveSelectionChangesAndLateReplies() = runBlocking {
        val entered = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val calls = mutableListOf<Pair<String, String?>>()
        val item = ModelPurpose("agent.new")
        val source = object : ModelConfiguration {
            private suspend fun record(operation: String) {
                calls += operation to currentCoroutineContext()[RequestManager]?.id
            }
            override suspend fun catalog(): ModelCatalog {
                record("catalog")
                if (currentCoroutineContext()[RequestManager]?.id == "assistant") {
                    entered.complete(Unit); release.await()
                }
                return ModelCatalog(listOf(item))
            }
            override suspend fun purpose(id: String): ModelPurposeDetail {
                record("purpose"); return ModelPurposeDetail(item)
            }
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave {
                record("save"); return ModelPurposeSave.Saved(ModelPurposeDetail(item))
            }
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? {
                record("provider"); return null
            }
        }
        val first = source.forManager("assistant")
        val second = first.forManager("work")
        val pending = async { first.catalog() }
        entered.await()
        second.catalog(); second.purpose("agent.new")
        second.save(item, ModelConfigurationDraft()); second.providerModels("demo", false, null)
        release.complete(Unit); pending.await()
        first.save(item, ModelConfigurationDraft())
        assertEquals(listOf("catalog" to "assistant", "catalog" to "work", "purpose" to "work",
            "save" to "work", "provider" to "work", "save" to "assistant"), calls)
        assertNull(currentCoroutineContext()[RequestManager])
        assertTrue(runCatching { source.forManager("") }.exceptionOrNull() is IllegalArgumentException)
    }

    @Test fun forManagerForwardsModelProfileOperations() = runBlocking {
        val calls = mutableListOf<Pair<String, String?>>()
        val emptyView = ModelProfilesView(revision = 2, active = "performance")
        val source = object : ModelConfiguration {
            private suspend fun record(op: String) {
                calls += op to currentCoroutineContext()[RequestManager]?.id
            }
            override suspend fun catalog() = ModelCatalog()
            override suspend fun purpose(id: String) = throw ModelPurposeNotFound(id)
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            override suspend fun profiles(): ModelProfilesView { record("profiles"); return emptyView }
            override suspend fun applyProfile(id: String): ModelProfilesView { record("apply:$id"); return emptyView }
            override suspend fun rollbackProfile(): ModelProfilesView { record("rollback"); return emptyView }
            override suspend fun saveProfile(id: String, input: ModelProfileSaveInput): ModelProfileSave {
                record("save:$id"); return ModelProfileSave.Saved(emptyView)
            }
            override suspend fun inheritanceCatalog(): ModelCatalog {
                record("inheritanceCatalog"); return ModelCatalog()
            }
            override suspend fun resetOverrides(request: ModelOverrideResetRequest): ModelOverrideResetOutcome {
                record("reset:${request.scope.kind.raw}")
                return ModelOverrideResetOutcome.Done(
                    ModelOverrideResetResult(
                        revision = "r2",
                        planned = emptyList(),
                        applied = emptyList(),
                        skipped = emptyList(),
                        unchanged = emptyList(),
                        counts = ModelInheritanceCounts(total = 0, byRoot = emptyMap(), plugins = 0),
                    ),
                )
            }
        }
        val scoped = source.forManager("work")
        scoped.profiles()
        scoped.applyProfile("economy")
        scoped.rollbackProfile()
        scoped.saveProfile("performance", ModelProfileSaveInput(revision = 2, name = "Performance"))
        scoped.inheritanceCatalog()
        scoped.resetOverrides(ModelOverrideResetRequest(ModelOverrideScope(ModelOverrideScopeKind.All), "r1", dryRun = false))
        assertEquals(
            listOf(
                "profiles" to "work",
                "apply:economy" to "work",
                "rollback" to "work",
                "save:performance" to "work",
                "inheritanceCatalog" to "work",
                "reset:all" to "work",
            ),
            calls,
        )
    }

    @Test fun profileSaveInputAndDraftPermissionModeSerializeCleanly() {
        val input = ModelProfileSaveInput(
            revision = 3,
            name = "Economy",
            description = "Lower cost",
            purposes = mapOf(
                "assistant" to ModelBinding(provider = "launcher.claude", model = "sonnet", effort = "medium", permissionMode = "plan"),
            ),
            launchers = mapOf(
                "gateway" to ModelProfileLauncherModels(model = "glm-5", smallModel = "", effort = null),
            ),
            tiers = mapOf(
                "fast" to ModelProfileTier(launcher = "claude", model = "haiku", effort = "low", speed = "fast", permissionMode = "acceptEdits", description = "Quick edits"),
            ),
        )
        val json = input.toJson().toString()
        assertTrue(json.contains("\"revision\":3"))
        assertTrue(json.contains("\"permission_mode\":\"plan\""))
        assertTrue(json.contains("\"small_model\":\"\""))
        assertFalse(json.contains("\"opus_model\""))
        assertFalse(json.contains("config_dir"))

        val launcherPurpose = ModelPurpose(
            id = "agent.new",
            kind = "launcher",
            revision = 5,
            fields = listOf("provider", "model", "effort", "permission_mode"),
        )
        val draft = ModelConfigurationDraft(provider = "launcher.claude", model = "opus", effort = "high", permissionMode = "auto")
        val patch = draft.patch(launcherPurpose)
        assertEquals("auto", patch["permission_mode"]?.toString()?.trim('"'))
        assertEquals("", draft.choosingProvider("launcher.codex").permissionMode)

        // Capture input emits minimal { revision, name, description?, capture: true, pin_resolved: true }.
        val captureWithDesc = ModelProfileSaveInput.capture(revision = 7, name = "Performance", description = "Fast models").toJson()
        assertEquals(setOf("revision", "name", "description", "capture", "pin_resolved"), captureWithDesc.keys)
        assertEquals("true", captureWithDesc["capture"]?.toString())
        assertEquals("true", captureWithDesc["pin_resolved"]?.toString())
        val captureNoDesc = ModelProfileSaveInput.capture(revision = 2, name = "Economy", description = "  ").toJson()
        assertEquals(setOf("revision", "name", "capture", "pin_resolved"), captureNoDesc.keys)
        assertEquals("true", captureNoDesc["capture"]?.toString())
        assertEquals("true", captureNoDesc["pin_resolved"]?.toString())

        // Cross-version compatibility: default speed ("standard") and empty permission_mode are omitted.
        val compat = ModelProfileSaveInput(
            revision = 4,
            name = "Compat",
            purposes = mapOf("assistant" to ModelBinding(provider = "launcher.claude", model = "sonnet", permissionMode = "")),
            tiers = mapOf(
                "standard" to ModelProfileTier(launcher = "claude", model = "sonnet", speed = "standard", permissionMode = ""),
                "quick" to ModelProfileTier(launcher = "claude", speed = "fast", permissionMode = "plan"),
            ),
        ).toJson().toString()
        assertFalse(compat.contains("\"speed\":\"standard\""))
        assertFalse(compat.contains("\"permission_mode\":\"\""))
        assertTrue(compat.contains("\"speed\":\"fast\""))
        assertTrue(compat.contains("\"permission_mode\":\"plan\""))
    }

    @Test fun decodesResolvedDefaultsLocalCliDefaultAndProfileResolutions() {
        val purpose = JsonCodec.decodeFromString<ModelPurpose>(
            """
            {
              "id": "assistant",
              "name": "Main chat",
              "group": "Everyday uses",
              "kind": "launcher",
              "revision": 3,
              "override": {},
              "effective": { "provider": "launcher.codex", "model": "gpt-6.2-sol", "effort": "high" },
              "effective_resolved": {
                "provider": "launcher.codex",
                "provider_name": "Codex",
                "model": "gpt-6.2-sol",
                "model_name": "GPT-6.2 Sol",
                "effort": "high",
                "origin_kind": "local_config",
                "origin_label": "Local Codex config (~/.codex/config.toml)",
                "origin_file": "~/.codex/config.toml",
                "jump_target": "agent:codex",
                "warning": "Local CLI default \"GPT-6.2 Sol\" is invalid",
                "warning_target": "agent:codex",
                "ignored_model": "GPT-6.2 Sol",
                "suggested_model": "gpt-6.2-sol",
                "model_efforts": ["low", "medium", "high"],
                "future_field": true
              }
            }
            """.trimIndent(),
        )
        assertEquals("Codex", purpose.effectiveResolved?.providerName)
        assertEquals("GPT-6.2 Sol", purpose.effectiveResolved?.modelName)
        assertEquals("agent:codex", purpose.effectiveResolved?.jumpTarget)
        assertEquals("gpt-6.2-sol", purpose.effectiveResolved?.suggestedModel)
        assertEquals(listOf("low", "medium", "high"), purpose.effectiveResolved?.modelEfforts)

        val models = JsonCodec.decodeFromString<ProviderModels>(
            """
            {
              "agent": "codex",
              "machine": "work",
              "models": [],
              "local_default": {
                "model": "gpt-6.2-sol",
                "model_name": "GPT-6.2 Sol",
                "effort": "high",
                "origin_file": "~/.codex/config.toml",
                "settings_target": "agent:codex",
                "warning": "Using fallback",
                "ignored_model": "GPT-6.2 Sol",
                "suggested_model": "gpt-6.2-sol"
              }
            }
            """.trimIndent(),
        )
        assertEquals("gpt-6.2-sol", models.localDefault?.model)
        assertEquals("agent:codex", models.localDefault?.settingsTarget)

        val profile = JsonCodec.decodeFromString<ModelProfile>(
            """
            {
              "id": "perf",
              "name": "Performance",
              "purposes_resolved": {
                "assistant": { "provider_name": "Codex", "model": "gpt-6.2-sol", "model_efforts": ["medium", "high"] }
              },
              "tiers_resolved": {
                "strong": { "provider_name": "Claude Code", "model": "opus", "effort": "high", "model_efforts": ["low", "high"] }
              }
            }
            """.trimIndent(),
        )
        assertEquals(listOf("medium", "high"), profile.purposesResolved["assistant"]?.modelEfforts)
        assertEquals("opus", profile.tiersResolved["strong"]?.model)
    }
}
