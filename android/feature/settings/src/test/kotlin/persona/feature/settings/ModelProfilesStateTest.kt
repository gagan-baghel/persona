package persona.feature.settings

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.*
import persona.core.hub.HubError
import persona.core.hub.HubFailure

class ModelProfilesStateTest {
    private val sampleProfile = ModelProfile(
        id = "performance",
        name = "Performance",
        description = "Use strong models",
        purposes = mapOf(
            "assistant" to ModelBinding(provider = "launcher.claude", model = "opus", effort = "high", permissionMode = "auto"),
            "kb" to ModelBinding(provider = "api.fast", model = "gpt-5-mini"),
        ),
        launchers = mapOf(
            "gateway" to ModelProfileLauncherModels(model = "glm-5", smallModel = ""),
        ),
        tiers = mapOf(
            "strong" to ModelProfileTier(launcher = "claude", model = "opus", effort = "high", speed = "fast", permissionMode = "acceptEdits", description = "Hard tasks"),
            "standard" to ModelProfileTier(launcher = "claude", model = "sonnet", effort = "medium", description = "Everyday tasks"),
        ),
        active = true,
        changes = emptyList(),
    )

    private val sampleView = ModelProfilesView(
        revision = 3,
        active = "performance",
        rollback = ModelProfileUndo(to = "economy", changes = listOf("assistant")),
        profiles = listOf(
            sampleProfile,
            ModelProfile(id = "economy", name = "Economy", active = false, changes = listOf("assistant")),
        ),
    )

    private fun fakeApi(
        onProfiles: suspend () -> ModelProfilesView? = { sampleView },
        onApply: suspend (String) -> ModelProfilesView = { sampleView.copy(active = it) },
        onRollback: suspend () -> ModelProfilesView = { sampleView.copy(active = "economy", rollback = null) },
        onSave: suspend (String, ModelProfileSaveInput) -> ModelProfileSave = { _, input ->
            ModelProfileSave.Saved(sampleView.copy(revision = input.revision + 1))
        },
    ) = object : ModelConfiguration {
        override suspend fun catalog() = ModelCatalog()
        override suspend fun purpose(id: String) = throw ModelPurposeNotFound(id)
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
        override suspend fun profiles() = onProfiles()
        override suspend fun applyProfile(id: String) = onApply(id)
        override suspend fun rollbackProfile() = onRollback()
        override suspend fun saveProfile(id: String, input: ModelProfileSaveInput) = onSave(id, input)
    }

    @Test fun modelProfilesLoadApplyRollbackSaveAndHandleErrors() = runBlocking {
        // Load success
        val model = ModelProfilesModel(fakeApi())
        assertNotNull(model.load())
        assertEquals(3L, model.state.value.view?.revision)
        assertFalse(model.state.value.unsupported)
        assertNull(model.state.value.error)

        // Apply profile
        assertTrue(model.apply("economy"))
        assertEquals("economy", model.state.value.view?.active)
        assertNull(model.state.value.actionError)

        // Rollback
        assertTrue(model.rollback())
        assertNull(model.state.value.view?.rollback)

        // Save success
        val input = ModelProfileSaveInput(revision = 3, name = "Performance")
        assertTrue(model.save("performance", input))
        assertEquals(4L, model.state.value.view?.revision)
        assertFalse(model.state.value.conflict)

        // Older hub (404 -> null) marks unsupported cleanly without error
        val oldHub = ModelProfilesModel(fakeApi(onProfiles = { null }))
        assertNull(oldHub.load())
        assertTrue(oldHub.state.value.unsupported)
        assertNull(oldHub.state.value.error)

        // 409 Conflict sets conflict flag and message
        val conflictModel = ModelProfilesModel(fakeApi(onSave = { _, _ -> ModelProfileSave.Conflict }))
        conflictModel.load()
        assertFalse(conflictModel.save("performance", input))
        assertTrue(conflictModel.state.value.conflict)
        assertNotNull(conflictModel.state.value.actionError)

        // Network/server errors surface cleanly
        val broken = ModelProfilesModel(
            fakeApi(
                onProfiles = { throw HubFailure(HubError.NoNetwork, "offline") },
                onApply = { throw HubFailure(HubError.Server, "failed", 500) },
                onRollback = { throw HubFailure(HubError.Server, "no rollback", 409) },
                onSave = { _, _ -> throw HubFailure(HubError.Server, "bad request", 400) },
            )
        )
        assertNull(broken.load())
        assertNotNull(broken.state.value.error)
        assertFalse(broken.apply("economy"))
        assertNotNull(broken.state.value.actionError)
        broken.clearErrors()
        assertNull(broken.state.value.error)
        assertNull(broken.state.value.actionError)
        assertFalse(broken.rollback())
        assertNotNull(broken.state.value.actionError)
        assertFalse(broken.save("performance", input))
        assertNotNull(broken.state.value.actionError)
    }

    @Test fun draftRoundTripAndDirtyDetection() {
        val draft = profileToDraft(sampleProfile, listOf("assistant", "agent.new", "kb", "inbox.triage"))
        assertEquals("Performance", draft.name)
        assertTrue(draft.purposes.getValue("assistant").included)
        assertFalse(draft.purposes.getValue("agent.new").included)
        assertEquals(2, draft.tiers.size)
        assertEquals(listOf("standard", "strong"), draft.tiers.map { it.name })
        assertFalse(isProfileDraftDirty(draft, draft))

        val edited = draft.copy(description = "Updated description")
        assertTrue(isProfileDraftDirty(edited, draft))
        val payload = draftToProfileInput(edited, revision = 3)
        assertEquals(3L, payload.revision)
        assertEquals("Updated description", payload.description)
        assertEquals(setOf("assistant", "kb"), payload.purposes?.keys)
        assertEquals("", payload.launchers?.get("gateway")?.smallModel)
        assertEquals(setOf("standard", "strong"), payload.tiers?.keys)
    }

    @Test fun draftValidationCatchesInvalidFieldsAndAllowsLegacyTierModel() {
        val validDraft = profileToDraft(sampleProfile)
        assertTrue(profileDraftProblems(validDraft).isEmpty())

        // Empty name & too-long description
        val badIdentity = validDraft.copy(name = "   ", description = "a".repeat(301))
        assertEquals(2, profileDraftProblems(badIdentity).size)

        // Invalid tier name, duplicate tier name, missing launcher, bad speed, bad model ID
        val badTiers = validDraft.copy(
            tiers = listOf(
                ModelProfileTierDraft(key = "1", name = "BadName", launcher = "", model = "bad model", effort = "ultra", speed = "warp", permissionMode = "invalid", description = "line1\nline2"),
                ModelProfileTierDraft(key = "2", name = "ok_tier", launcher = "claude"),
                ModelProfileTierDraft(key = "3", name = "ok_tier", launcher = "claude"),
            )
        )
        val problems = profileDraftProblems(badTiers)
        assertTrue("expected multiple validation problems, got $problems", problems.size >= 7)

        // Unchanged legacy model ID on existing tier is preserved without blocking save
        val legacyTier = ModelProfileTierDraft(
            key = "legacy",
            originalName = "legacy",
            originalModel = "legacy model id with spaces?",
            name = "legacy",
            launcher = "claude",
            model = "legacy/custom:1",
        )
        val legacyDraft = validDraft.copy(tiers = listOf(legacyTier.copy(originalModel = "legacy/custom:1")))
        assertTrue(profileDraftProblems(legacyDraft).isEmpty())
    }

    @Test fun showsEffortSupportsChatEffortMarkedProviders() {
        val triage = ModelPurpose(id = "inbox.triage", kind = "api", fields = listOf("provider", "model", "effort"))
        val plainChat = ModelProvider(id = "api.chat", kind = "api", api = "chat", chatEffort = false)
        val markedChat = plainChat.copy(chatEffort = true)
        assertFalse(showsEffort(triage, plainChat))
        assertTrue(showsEffort(triage, markedChat))
    }

    @Test fun codexEffortDraftsUseTheLaunchersAgentAndPreserveCapturedValues() {
        val providers = listOf(
            ModelProvider(id = "launcher.custom", agent = "codex"),
            ModelProvider(id = "launcher.codex", agent = "claude"),
        )
        val profile = ModelProfile(
            id = "work",
            name = "Work",
            purposes = mapOf("assistant" to ModelBinding(provider = "launcher.custom", effort = "minimal")),
            launchers = mapOf("custom" to ModelProfileLauncherModels(effort = "ultra")),
            tiers = mapOf("dev" to ModelProfileTier(launcher = "custom", effort = "ultra")),
        )
        val draft = profileToDraft(profile)
        assertTrue(profileDraftProblems(draft, providers).isEmpty())
        assertTrue(profileDraftProblems(draft).isEmpty())
        val input = draftToProfileInput(draft.copy(name = "Work profile"), revision = 1)
        assertEquals("minimal", input.purposes?.get("assistant")?.effort)
        assertEquals("ultra", input.launchers?.get("custom")?.effort)
        assertEquals("ultra", input.tiers?.get("dev")?.effort)

        val purpose = draft.purposes.getValue("assistant")
        val tier = draft.tiers.single()
        val claude = draft.copy(
            purposes = mapOf("assistant" to purpose.copy(provider = "launcher.codex")),
            tiers = listOf(tier.copy(launcher = "claude")),
        )
        assertEquals(2, profileDraftProblems(claude, providers).size)
        assertEquals(1, profileDraftProblems(draft.copy(tiers = listOf(tier.copy(effort = "bogus"))), providers).size)
    }

    @Test fun effortChoicesUseCatalogAndKeepOnlyValidEfforts() {
        val provider = ModelProvider(id = "launcher.custom", agent = "codex")
        val codex = listOf("minimal", "low", "medium", "high", "xhigh", "max", "ultra")
        assertEquals(codex, profilePickerEffortLevels(provider.id, listOf(provider), null, emptyList(), null, null))

        val models = listOf(AgentModel(id = "gpt-test", efforts = listOf("minimal", "high", "ultra")))
        assertEquals(
            listOf("minimal", "high", "ultra"),
            profilePickerEffortLevels(provider.id, listOf(provider), "gpt-test", models, null, "bogus"),
        )
        assertEquals(
            ModelProfileRules.EFFORT_LEVELS + "ultra",
            profilePickerEffortLevels(provider.id, emptyList(), null, emptyList(), null, "ultra"),
        )
        assertEquals(
            ModelProfileRules.EFFORT_LEVELS,
            profilePickerEffortLevels("launcher.claude", emptyList(), null, emptyList(), null, "ultra"),
        )
    }

    @Test fun draftToProfileInputOmitsDefaultStandardSpeedAndEmptyPermissionMode() {
        val compatProfile = ModelProfile(
            id = "compat",
            name = "Compat",
            purposes = mapOf("assistant" to ModelBinding(provider = "launcher.claude", model = "sonnet-4")),
            tiers = mapOf(
                "standard" to ModelProfileTier(launcher = "claude", model = "sonnet-4", speed = "standard"),
                "quick" to ModelProfileTier(launcher = "claude", speed = "fast", permissionMode = "plan"),
            ),
        )
        val draft = profileToDraft(compatProfile)
        assertFalse(isProfileDraftDirty(draft, draft))
        val input = draftToProfileInput(draft, revision = 4)
        val json = input.toJson().toString()
        assertNull(input.purposes?.get("assistant")?.permissionMode)
        assertNull(input.tiers?.get("standard")?.speed)
        assertNull(input.tiers?.get("standard")?.permissionMode)
        assertEquals("fast", input.tiers?.get("quick")?.speed)
        assertEquals("plan", input.tiers?.get("quick")?.permissionMode)
        assertFalse(input.capture)
        assertFalse(json.contains("\"speed\":\"standard\""))
        assertFalse(json.contains("\"capture\""))
    }

    @Test fun parseProfileChangeHandlesDottedPurposesAndDottedLaunchers() {
        assertEquals(ParsedProfileChange.Purpose("assistant"), parseProfileChange("assistant"))
        assertEquals(ParsedProfileChange.Purpose("agent.new"), parseProfileChange("agent.new"))
        assertEquals(ParsedProfileChange.Purpose("inbox.triage"), parseProfileChange("inbox.triage"))
        assertEquals(ParsedProfileChange.Purpose("agent.delegate"), parseProfileChange("agent.delegate"))
        assertEquals(ParsedProfileChange.Launcher("gw", "small_model"), parseProfileChange("gw.small_model"))
        assertEquals(ParsedProfileChange.Launcher("relay.example.com", "effort"), parseProfileChange("relay.example.com.effort"))
        assertEquals(ParsedProfileChange.Other("custom.unknown_field"), parseProfileChange("custom.unknown_field"))
        assertEquals(
            ParsedProfileChange.Purpose("custom.purpose"),
            parseProfileChange("custom.purpose", knownPurposeIds = listOf("custom.purpose")),
        )
    }

    @Test fun profileApplyDriftCoversAllSwitchScenarios() {
        val cleanPerf = ModelProfile(id = "performance", name = "Performance", active = true, changes = emptyList())
        val cleanEcon = ModelProfile(id = "economy", name = "Economy", active = false, changes = emptyList())
        val driftedPerf = cleanPerf.copy(changes = listOf("kb"))
        val driftedEcon = cleanEcon.copy(changes = listOf("assistant"))

        // Zero drift on both target and active
        assertEquals(
            ProfileApplyDrift(emptyList(), emptyList(), hasDrift = false, hasActiveDrift = false, canCaptureActiveFirst = true),
            profileApplyDrift(cleanEcon, cleanPerf),
        )
        // Drift on both target and active
        assertEquals(
            ProfileApplyDrift(listOf("assistant"), listOf("kb"), hasDrift = true, hasActiveDrift = true, canCaptureActiveFirst = true),
            profileApplyDrift(driftedEcon, driftedPerf),
        )
        // Zero target drift, active profile drifted
        assertEquals(
            ProfileApplyDrift(emptyList(), listOf("kb"), hasDrift = true, hasActiveDrift = true, canCaptureActiveFirst = true),
            profileApplyDrift(cleanEcon, driftedPerf),
        )
        // Re-applying active profile with drift
        assertEquals(
            ProfileApplyDrift(listOf("kb"), emptyList(), hasDrift = true, hasActiveDrift = false, canCaptureActiveFirst = false),
            profileApplyDrift(driftedPerf, driftedPerf),
        )
        // Switching with no active profile
        assertEquals(
            ProfileApplyDrift(listOf("assistant"), emptyList(), hasDrift = true, hasActiveDrift = false, canCaptureActiveFirst = false),
            profileApplyDrift(driftedEcon, null),
        )
    }

    @Test fun captureAndCaptureActiveAndApplyHandleSuccessConflictAndPartialFailure() = runBlocking {
        // 1. Capture sends minimal capture=true payload and handles 409 conflict
        val capturedInputs = mutableListOf<Pair<String, ModelProfileSaveInput>>()
        var failConflict = true
        val captureModel = ModelProfilesModel(
            fakeApi(
                onSave = { id, input ->
                    capturedInputs += id to input
                    if (failConflict) {
                        failConflict = false
                        ModelProfileSave.Conflict
                    } else {
                        ModelProfileSave.Saved(sampleView.copy(revision = input.revision + 1))
                    }
                },
            ),
        )
        assertNotNull(captureModel.load())
        assertFalse(captureModel.capture(sampleProfile))
        assertTrue(captureModel.state.value.conflict)
        assertNotNull(captureModel.state.value.actionError)
        assertEquals(1, capturedInputs.size)
        assertTrue(capturedInputs[0].second.capture)
        assertTrue(capturedInputs[0].second.pinResolved)
        assertNull(capturedInputs[0].second.purposes)
        assertNull(capturedInputs[0].second.launchers)
        assertNull(capturedInputs[0].second.tiers)
        assertEquals(3L, capturedInputs[0].second.revision)
        assertEquals("Performance", capturedInputs[0].second.name)
        assertEquals("Use strong models", capturedInputs[0].second.description)

        assertTrue(captureModel.capture(sampleProfile, revision = 4))
        assertFalse(captureModel.state.value.conflict)
        assertEquals(5L, captureModel.state.value.view?.revision)

        // Blank profile name is preserved as blank rather than silently replaced with fallback id.
        val blankNameProfile = sampleProfile.copy(id = "blank_id", name = "")
        assertTrue(captureModel.capture(blankNameProfile, revision = 5))
        assertEquals("", capturedInputs.last().second.name)

        // 2. captureActiveAndApply succeeds in order: capture active -> apply target
        val ops = mutableListOf<String>()
        val active = sampleProfile.copy(changes = listOf("assistant"))
        val target = ModelProfile(id = "economy", name = "Economy", active = false, changes = listOf("assistant"))
        val okModel = ModelProfilesModel(
            fakeApi(
                onProfiles = { sampleView.copy(profiles = listOf(active, target)) },
                onSave = { id, input ->
                    ops += "capture:$id:${input.capture}:${input.revision}"
                    ModelProfileSave.Saved(
                        sampleView.copy(
                            revision = input.revision + 1,
                            profiles = listOf(active.copy(changes = emptyList()), target),
                        ),
                    )
                },
                onApply = { id ->
                    ops += "apply:$id"
                    sampleView.copy(
                        revision = 4,
                        active = id,
                        profiles = listOf(active.copy(active = false, changes = emptyList()), target.copy(active = true, changes = emptyList())),
                    )
                },
            ),
        )
        assertNotNull(okModel.load())
        assertEquals(CaptureAndApplyResult.Applied, okModel.captureActiveAndApply(active, target))
        assertEquals(listOf("capture:performance:true:3", "apply:economy"), ops)
        assertEquals("economy", okModel.state.value.view?.active)
        assertNull(okModel.state.value.actionError)

        // 3. captureActiveAndApply aborts apply when capture fails (error or 409)
        val abortOps = mutableListOf<String>()
        val abortModel = ModelProfilesModel(
            fakeApi(
                onProfiles = { sampleView.copy(profiles = listOf(active, target)) },
                onSave = { id, _ ->
                    abortOps += "capture:$id"
                    throw HubFailure(HubError.Server, "capture rejected", 400)
                },
                onApply = { id ->
                    abortOps += "apply:$id"
                    sampleView
                },
            ),
        )
        assertNotNull(abortModel.load())
        assertEquals(CaptureAndApplyResult.CaptureFailed, abortModel.captureActiveAndApply(active, target))
        assertEquals(listOf("capture:performance"), abortOps)
        assertNotNull(abortModel.state.value.actionError)

        // 4. captureActiveAndApply keeps captured state when apply fails after capture
        val partialModel = ModelProfilesModel(
            fakeApi(
                onProfiles = { sampleView.copy(profiles = listOf(active, target)) },
                onSave = { _, input ->
                    ModelProfileSave.Saved(
                        sampleView.copy(
                            revision = input.revision + 1,
                            profiles = listOf(active.copy(changes = emptyList()), target),
                        ),
                    )
                },
                onApply = { throw HubFailure(HubError.Server, "target provider missing", 400) },
            ),
        )
        assertNotNull(partialModel.load())
        assertEquals(CaptureAndApplyResult.ApplyFailedAfterCapture, partialModel.captureActiveAndApply(active, target))
        assertEquals(4L, partialModel.state.value.view?.revision)
        assertTrue(partialModel.state.value.view?.profiles?.first { it.id == "performance" }?.changes.orEmpty().isEmpty())
        assertNotNull(partialModel.state.value.actionError)
    }

    @Test fun parsesOriginTargetsFiltersEffortsAndResolvesDefaultEffortSafely() {
        assertEquals(OriginJumpTarget.Purpose("agent.new"), parseOriginJumpTarget("purpose:agent.new"))
        assertEquals(OriginJumpTarget.Agent("codex"), parseOriginJumpTarget("agent:codex"))
        assertEquals(OriginJumpTarget.Providers, parseOriginJumpTarget("providers"))
        assertNull(parseOriginJumpTarget(""))
        assertNull(parseOriginJumpTarget("purpose:"))
        assertNull(parseOriginJumpTarget("unknown:x"))

        val models = listOf(
            AgentModel(
                id = "gpt-6.2-sol",
                name = "GPT-6.2 Sol",
                resolved = "gpt-6.2-sol-2026",
                aliases = listOf("sol"),
                isDefault = true,
                efforts = listOf("medium", "high"),
                defaultEffort = "high",
            ),
            AgentModel(id = "o3", name = "o3", efforts = listOf("low", "medium", "high")),
        )
        // Filters by matched id, alias, or resolved id, and retains an existing custom effort.
        assertEquals(listOf("medium", "high"), filteredEffortLevels("SOL", models))
        assertEquals(listOf("medium", "high"), filteredEffortLevels("gpt-6.2-sol-2026", models))
        assertEquals(listOf("medium", "high"), filteredEffortLevels("", models))
        assertEquals(listOf("low", "medium", "high"), filteredEffortLevels("o3", models))
        assertEquals(listOf("medium", "high", "xhigh"), filteredEffortLevels("gpt-6.2-sol", models, currentEffort = "xhigh"))
        assertEquals(
            listOf("low", "high"),
            filteredEffortLevels("unknown-id", emptyList(), resolvedEfforts = listOf("low", "high")),
        )

        // Never echoes a purpose's own saved effort override back as the "Follow default" value.
        val resolvedFromParent = ResolvedBinding(
            provider = "launcher.codex",
            providerName = "Codex",
            model = "gpt-6.2-sol",
            modelName = "GPT-6.2 Sol",
            effort = "high",
            originLabel = "Follows New agent",
            modelEfforts = listOf("medium", "high"),
        )
        val inheritedPurpose = ModelPurpose(
            id = "assistant",
            name = "Main chat",
            group = "Everyday",
            kind = "launcher",
            override = ModelBinding(),
            effective = ModelBinding(provider = "launcher.codex", model = "gpt-6.2-sol", effort = "high"),
            effectiveResolved = resolvedFromParent,
        )
        val listWithLocal = ProviderModels(
            agent = "codex",
            models = models,
            localDefault = LocalCLIDefault(model = "gpt-6.2-sol", modelName = "GPT-6.2 Sol", effort = "medium"),
        )
        assertEquals("high", purposeDefaultEffort(inheritedPurpose, "", "", listWithLocal))

        val overriddenPurpose = inheritedPurpose.copy(
            override = ModelBinding(effort = "low"),
            effectiveResolved = resolvedFromParent.copy(effort = "low"),
        )
        assertEquals(
            "medium",
            purposeDefaultEffort(overriddenPurpose, "", "", ProviderModels(agent = "codex", models = emptyList(), localDefault = LocalCLIDefault(effort = "medium"))),
        )
        assertEquals("high", purposeDefaultEffort(overriddenPurpose, "", "", listWithLocal))
    }

    @Test fun createDeactivateDeleteSaveAndApplyAndChildOverrideReset() = runBlocking {
        assertEquals("work-fast", suggestProfileId("Work Fast", emptyList()))
        assertEquals("work-fast-2", suggestProfileId("Work Fast", listOf("work-fast")))
        assertEquals("profile-2", suggestProfileId("极速", listOf("profile-1")))
        assertEquals("rollback-2", suggestProfileId("rollback", emptyList()))
        assertFalse(validateNewProfile("Rollback", "rollback", "", emptyList()).ok)

        val valid = validateNewProfile("Daily", "daily", "Everyday", listOf("economy"))
        assertTrue(valid.ok)
        assertFalse(validateNewProfile("Daily", "economy", "", listOf("economy")).ok)
        assertFalse(validateNewProfile("Daily", "Bad ID", "", emptyList()).ok)

        var revision = 3L
        var view = sampleView
        var conflictDelete = true
        var failApply = true
        val model = ModelProfilesModel(
            object : ModelConfiguration {
                override suspend fun catalog() = ModelCatalog()
                override suspend fun purpose(id: String) = throw ModelPurposeNotFound(id)
                override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
                override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
                override suspend fun profiles() = view
                override suspend fun applyProfile(id: String): ModelProfilesView {
                    if (failApply) throw HubFailure(HubError.Server, "apply failed", 500)
                    revision++
                    view = view.copy(revision = revision, active = id)
                    return view
                }
                override suspend fun rollbackProfile() = view
                override suspend fun saveProfile(id: String, input: ModelProfileSaveInput): ModelProfileSave {
                    revision++
                    val added = ModelProfile(id = id, name = input.name, description = input.description, active = id == view.active)
                    val updated = view.profiles.filterNot { it.id == id } + added
                    view = view.copy(revision = revision, profiles = updated)
                    return ModelProfileSave.Saved(view)
                }
                override suspend fun deactivateProfile(): ModelProfilesView {
                    revision++
                    view = view.copy(revision = revision, active = null, profiles = view.profiles.map { it.copy(active = false) })
                    return view
                }
                override suspend fun deleteProfile(id: String, revision: Long?): ModelProfileSave {
                    if (conflictDelete) return ModelProfileSave.Conflict
                    view = view.copy(revision = (revision ?: 0L) + 1L, profiles = view.profiles.filterNot { it.id == id })
                    return ModelProfileSave.Saved(view)
                }
            },
        )
        assertNotNull(model.load())
        assertTrue(model.create("custom-one", "Custom One", "Desc"))
        assertTrue(model.state.value.view?.profiles?.any { it.id == "custom-one" } == true)

        assertTrue(model.deactivate())
        assertNull(model.state.value.view?.active)

        assertFalse(model.delete("custom-one"))
        assertTrue(model.state.value.conflict)
        conflictDelete = false
        assertTrue(model.delete("custom-one"))
        assertFalse(model.state.value.view?.profiles?.any { it.id == "custom-one" } == true)

        val failResult = model.saveAndApply("performance", ModelProfileSaveInput(revision = 5, name = "Performance v2"))
        assertEquals(SaveAndApplyResult.ApplyFailedAfterSave, failResult)
        assertNotNull(model.state.value.actionError)

        failApply = false
        val okResult = model.saveAndApply("performance", ModelProfileSaveInput(revision = 6, name = "Performance v2"))
        assertEquals(SaveAndApplyResult.Applied, okResult)
        assertNull(model.state.value.actionError)

        // Child override detection excludes runtime-only/non-scheme fields, and resetOverride preserves runtime.
        val runtimeOnly = ModelPurpose(
            id = "assistant.main",
            name = "Main chat",
            group = "Everyday",
            parent = "assistant",
            override = ModelBinding(),
            fields = listOf("provider", "model", "effort", "runtime"),
        )
        val pinnedChild = ModelPurpose(
            id = "lark.agent",
            name = "Lark /agent",
            group = "Agents",
            parent = "agent.new",
            override = ModelBinding(model = "sonnet"),
            effective = ModelBinding(provider = "launcher.claude", model = "sonnet"),
            revision = 7,
            fields = listOf("provider", "model", "effort", "runtime"),
        )
        assertFalse(hasChildOverride(runtimeOnly))
        assertTrue(hasChildOverride(pinnedChild))

        var savedDraft: ModelConfigurationDraft? = null
        var clearedCatalog = ModelCatalog(listOf(runtimeOnly, pinnedChild.copy(override = ModelBinding(), revision = 8)))
        val catalogModel = ModelCatalogModel(
            object : ModelConfiguration {
                override suspend fun catalog() = clearedCatalog
                override suspend fun purpose(id: String) = throw ModelPurposeNotFound(id)
                override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave {
                    savedDraft = draft
                    val patch = draft.patch(purpose)
                    assertFalse("resetOverride must preserve runtime", patch.containsKey("runtime"))
                    clearedCatalog = ModelCatalog(listOf(runtimeOnly, pinnedChild.copy(override = ModelBinding(), revision = 8)))
                    return ModelPurposeSave.Saved(ModelPurposeDetail(clearedCatalog.purposes.last()))
                }
                override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            },
        )
        catalogModel.load()
        assertTrue(catalogModel.resetOverride(pinnedChild))
        assertEquals(false, savedDraft?.clearsRuntime)
        assertTrue(pinnedChildOverrides(catalogModel.state.value.catalog?.purposes.orEmpty()).isEmpty())
    }
}
