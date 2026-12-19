import Foundation
import Testing
@testable import Persona
import PersonaWire

@MainActor
struct ModelProfilesModelTests {
    private static let catalogJSON = #"""
    {
      "revision": 4,
      "active": "performance",
      "profiles": [
        {
          "id": "performance",
          "name": "Performance",
          "description": "Fast models",
          "active": true,
          "changes": ["assistant", "gw.small_model"],
          "purposes": {
            "assistant": {"provider": "launcher.gw", "model": "old-model"}
          },
          "launchers": {
            "gw": {"model": "old-model", "small_model": "old-small"}
          },
          "tiers": {
            "strong": {"launcher": "gw", "model": "opus-4", "description": "Hard tasks"}
          }
        },
        {
          "id": "economy",
          "name": "Economy",
          "description": "Daily driver",
          "active": false,
          "changes": ["assistant", "kb", "gw.small_model"],
          "purposes": {
            "assistant": {"provider": "launcher.gw", "model": "sonnet-4"},
            "kb": {}
          },
          "launchers": {
            "gw": {"small_model": ""}
          },
          "tiers": {
            "standard": {"launcher": "gw", "model": "sonnet-4", "speed": "standard"}
          }
        }
      ],
      "events": []
    }
    """#

    private func decodeJSON(_ data: Data) throws -> [String: Any] {
        try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    @Test func collaborationRoleDraftNormalizesHandleAndRefusesOccupiedNames() {
        var draft = CollaborationRoleDraft(id: nil, role: nil)
        draft.primary = ModelExecutionCandidate(launcher: "local")
        draft.handle = " @2nd_review "
        #expect(draft.cleanedHandle == "2nd_review")
        #expect(draft.validate(originalID: nil, role: nil, reservedHandles: []) == nil)
        #expect(draft.validate(originalID: nil, role: nil, reservedHandles: ["2nd_review"]) == .taken)
        #expect(draft.validate(originalID: "2nd_review", role: nil, reservedHandles: ["2nd_review"]) == nil)

        draft.handle = "@supervise"
        #expect(draft.validate(originalID: nil, role: nil, reservedHandles: []) == .taken)
        draft.handle = "@Uppercase"
        #expect(draft.validate(originalID: nil, role: nil, reservedHandles: []) == .handle)
    }

    @Test func collaborationRoleDraftKeepsServerBindingFieldsAndFallbackOrderWhenRenamed() throws {
        let role = try JSON.decoder.decode(ModelRole.self, from: Data(#"""
        {
          "launcher": "local",
          "candidates": [
            {"launcher":"local","runtime":"local","channel":"strict","model":"primary","permission_mode":"plan"},
            {"launcher":"local","model":"middle"},
            {"launcher":"local","model":"last","speed":"fast"}
          ]
        }
        """#.utf8))
        var draft = CollaborationRoleDraft(id: "review", role: role)
        draft.handle = "@quality"
        draft.displayName = " Quality "
        draft.moveFallback(draft.fallbacks[1].id, by: -1)
        let update = draft.update(revision: 12, originalID: "review")
        let payload = try decodeJSON(JSON.encoder.encode(update))
        let candidates = try #require(payload["candidates"] as? [[String: Any]])
        #expect(payload["revision"] as? Int == 12)
        #expect(payload["previous_id"] as? String == "review")
        #expect(payload["display_name"] as? String == "Quality")
        #expect(candidates.compactMap { $0["model"] as? String } == ["primary", "last", "middle"])
        #expect(candidates.first?["permission_mode"] as? String == "plan")
    }

    @Test func collaborationRolePolicyDecodesCanonicalizesAndLocksAReadonlyRole() throws {
        let role = try JSON.decoder.decode(ModelRole.self, from: Data(#"""
        {
          "launcher": "local",
          "candidate_policy": "ordered",
          "delegation_mode": "always",
          "readonly": true,
          "candidates": [
            {"launcher":"local","model":"primary","permission_mode":"auto"},
            {"launcher":"local","model":"last","permission_mode":"plan"}
          ]
        }
        """#.utf8))
        #expect(role.fallbackPolicy == .ordered)
        #expect(role.delegation == .always)
        #expect(role.readonly)
        var draft = CollaborationRoleDraft(id: "review", role: role)
        #expect(draft.readonly && draft.delegationMode == .always && draft.candidatePolicy == .ordered)
        #expect(draft.primary.permissionMode == nil, "a stale write mode is cleared when a read-only role opens")
        draft.primary.permissionMode = "auto"
        #expect(draft.validate(originalID: "review", role: role, reservedHandles: ["review"]) == .readonlyPermission)
        let enabled = try #require(draft.diversityIssue)
        #expect(enabled == .source)
        draft.primary.permissionMode = "plan"
        #expect(draft.validate(originalID: "review", role: role, reservedHandles: ["review"]) == nil)
        let payload = try decodeJSON(JSON.encoder.encode(draft.update(revision: 9, originalID: "review")))
        #expect(payload["candidate_policy"] as? String == "ordered")
        #expect(payload["delegation_mode"] as? String == "always")
        #expect(payload["readonly"] as? Bool == true)
        var candidates = try #require(payload["candidates"] as? [[String: Any]])
        #expect(candidates.first?["permission_mode"] as? String == "plan")
        #expect(candidates.last?["permission_mode"] as? String == "plan", "a read-only fallback is kept")
        draft.fallbacks[0].candidate.permissionMode = "bypassPermissions"
        let cleared = try decodeJSON(JSON.encoder.encode(draft.update(revision: 9, originalID: "review")))
        candidates = try #require(cleared["candidates"] as? [[String: Any]])
        #expect(candidates.last?["permission_mode"] == nil, "a write fallback is cleared on save")

        // Prefer is stored as the canonical empty string; pace is sent explicitly when there are fallbacks.
        draft.readonly = false
        draft.delegationMode = .prefer
        draft.candidatePolicy = .pace
        let canonical = try decodeJSON(JSON.encoder.encode(draft.update(revision: 9, originalID: "review")))
        #expect(canonical["delegation_mode"] as? String == "")
        #expect(canonical["candidate_policy"] as? String == "pace")
        var single = CollaborationRoleDraft(id: "review", role: nil)
        single.primary = ModelExecutionCandidate(launcher: "local")
        single.delegationMode = .prefer
        let singlePayload = try decodeJSON(JSON.encoder.encode(single.update(revision: 1, originalID: nil)))
        #expect(singlePayload["candidate_policy"] == nil)
        #expect(singlePayload["delegation_mode"] as? String == "")
    }

    @Test func fallbackDiversityIsAdvisoryAndModelProfileTiersKeepTheContract() throws {
        #expect(ModelRolePolicy.fallbackDiversity([
            .init(launcher: "a", model: "one"), .init(launcher: "a", model: "two"),
        ]) == .source)
        #expect(ModelRolePolicy.fallbackDiversity([
            .init(launcher: "a", model: "one"), .init(launcher: "b", model: "one"),
        ]) == .model)
        #expect(ModelRolePolicy.fallbackDiversity([
            .init(launcher: "a", model: "one"), .init(launcher: "b", model: "two"),
        ]) == nil)
        #expect(ModelRolePolicy.fallbackDiversity([.init(launcher: "a", model: "one")]) == nil)

        let tier = ModelProfileTier(launcher: "local", model: "m", permissionMode: "plan",
                                     candidatePolicy: "ordered", delegationMode: "always", readonly: true)
        let decoded = try JSON.decoder.decode(ModelProfileTier.self, from: JSON.encoder.encode(tier))
        #expect(decoded.candidatePolicy == "ordered")
        #expect(decoded.delegationMode == "always")
        #expect(decoded.readonly)
        let canonical = ModelProfileTier(launcher: "local", model: "m", candidatePolicy: "pace", delegationMode: "prefer")
        let payload = try decodeJSON(JSON.encoder.encode(canonical))
        #expect(payload["candidate_policy"] == nil)
        #expect(payload["delegation_mode"] == nil)
        #expect(payload["readonly"] == nil)
    }

    @Test func collaborationRoleDraftRequiresAnExecutionBindingUnlessSupervisionInherits() throws {
        let role = try JSON.decoder.decode(ModelRole.self, from: Data(#"""
        {"launcher":"local","built_in":true,"inherited":true}
        """#.utf8))
        var draft = CollaborationRoleDraft(id: "supervise", role: role)
        draft.primary = ModelExecutionCandidate()
        #expect(draft.validate(originalID: "supervise", role: role, reservedHandles: ["supervise"]) == nil)
        let payload = try decodeJSON(JSON.encoder.encode(draft.update(revision: 8, originalID: "supervise")))
        #expect(payload["inherit"] as? Bool == true)
        #expect(payload["previous_id"] == nil)

        draft.inherit = false
        #expect(draft.validate(originalID: "supervise", role: role, reservedHandles: ["supervise"]) == .runtime)
        draft.primary = ModelExecutionCandidate(launcher: "local")
        draft.fallbacks.append(.init(candidate: ModelExecutionCandidate()))
        #expect(draft.validate(originalID: "supervise", role: role, reservedHandles: ["supervise"]) == .runtime)
        draft.fallbacks.removeAll()
        draft.description = "two\nlines"
        #expect(draft.validate(originalID: "supervise", role: role, reservedHandles: ["supervise"]) == .description)
    }

    // MARK: - Wire serialization & cross-version compatibility

    @Test func captureInputEmitsMinimalPayloadWithPinResolvedPreservingTiersAndOmittingBlankDescription() throws {
        let withDesc = ModelProfileSaveInput.capture(revision: 7, name: " Performance ", description: " Fast models ")
        let obj = try decodeJSON(JSON.encoder.encode(withDesc))
        #expect(Set(obj.keys) == ["revision", "name", "description", "capture", "pin_resolved"])
        #expect(obj["revision"] as? Int == 7)
        #expect(obj["name"] as? String == "Performance")
        #expect(obj["description"] as? String == "Fast models")
        #expect(obj["capture"] as? Bool == true)
        #expect(obj["pin_resolved"] as? Bool == true)

        let noDesc = ModelProfileSaveInput.capture(revision: 2, name: "Economy", description: "   ")
        let objNoDesc = try decodeJSON(JSON.encoder.encode(noDesc))
        #expect(Set(objNoDesc.keys) == ["revision", "name", "capture", "pin_resolved"])
        #expect(objNoDesc["description"] == nil)
        #expect(objNoDesc["purposes"] == nil)
        #expect(objNoDesc["launchers"] == nil)
        #expect(objNoDesc["tiers"] == nil)
        #expect(objNoDesc["capture"] as? Bool == true)
        #expect(objNoDesc["pin_resolved"] as? Bool == true)
    }

    @Test func saveInputOmitsDefaultStandardSpeedEmptyPermissionModeAndRuntimeForOlderHubs() throws {
        let profile = ModelProfile(
            id: "compat",
            name: "Compat",
            purposes: [
                "assistant": ModelBinding(provider: "launcher.claude", model: "sonnet-4", effort: "", runtime: "cli", permissionMode: ""),
                "kb": ModelBinding(),
            ],
            launchers: [
                "gw": ModelProfileLauncherModels(model: "sonnet-4", smallModel: ""),
            ],
            tiers: [
                "standard": ModelProfileTier(launcher: "claude", model: "sonnet-4", speed: "standard", permissionMode: ""),
                "quick": ModelProfileTier(launcher: "claude", speed: "fast", permissionMode: "plan"),
            ]
        )
        let draft = ModelProfilesLogic.profileToDraft(profile)
        let input = ModelProfilesLogic.draftToSaveInput(draft, revision: 4)
        let encoded = try JSON.encoder.encode(input)
        let obj = try decodeJSON(encoded)

        #expect(obj["capture"] == nil)
        let purposes = try #require(obj["purposes"] as? [String: [String: Any]])
        #expect(purposes["assistant"]?["provider"] as? String == "launcher.claude")
        #expect(purposes["assistant"]?["model"] as? String == "sonnet-4")
        #expect(purposes["assistant"]?["permission_mode"] == nil)
        #expect(purposes["assistant"]?["runtime"] == nil)
        #expect(purposes["assistant"]?["effort"] == nil)
        #expect(purposes["kb"]?.isEmpty == true, "empty binding stays {} to mean follow default")

        let launchers = try #require(obj["launchers"] as? [String: [String: Any]])
        #expect(launchers["gw"]?["model"] as? String == "sonnet-4")
        #expect(launchers["gw"]?["small_model"] as? String == "", "empty string explicitly clears launcher field on switch")
        #expect(launchers["gw"]?["subagent_model"] == nil)

        let tiers = try #require(obj["tiers"] as? [String: [String: Any]])
        #expect(tiers["standard"]?["launcher"] as? String == "claude")
        #expect(tiers["standard"]?["model"] as? String == "sonnet-4")
        #expect(tiers["standard"]?["speed"] == nil, "default standard speed must be omitted for older hubs")
        #expect(tiers["standard"]?["permission_mode"] == nil)
        #expect(tiers["quick"]?["speed"] as? String == "fast")
        #expect(tiers["quick"]?["permission_mode"] as? String == "plan")

        // Also check direct ModelProfileTier encoding omits standard speed even when constructed directly.
        let directTier = try decodeJSON(JSON.encoder.encode(ModelProfileTier(launcher: "claude", speed: "standard", permissionMode: "  ")))
        #expect(directTier["speed"] == nil)
        #expect(directTier["permission_mode"] == nil)
    }

    @Test func olderHubPermissionModeVisibilityHidesEmptyControlsButKeepsExistingValues() {
        let olderHubPurposes = [
            ModelPurpose(id: "assistant", name: "Main Chat", group: "Default", kind: "launcher",
                         override: ModelBinding(), effective: ModelBinding(), revision: 1,
                         fields: ["provider", "model", "effort"]),
            ModelPurpose(id: "agent.new", name: "Agents", group: "Default", kind: "launcher",
                         override: ModelBinding(), effective: ModelBinding(), revision: 1,
                         fields: ["provider", "model"]),
        ]
        #expect(!ModelProfileRules.hubSupportsPermissionMode(purposes: olderHubPurposes))
        #expect(!ModelProfileRules.showsPurposePermissionMode(
            purposeID: "assistant", currentValue: "", catalogPurpose: olderHubPurposes[0], hubSupportsPermissionMode: false))
        #expect(ModelProfileRules.showsPurposePermissionMode(
            purposeID: "assistant", currentValue: "plan", catalogPurpose: olderHubPurposes[0], hubSupportsPermissionMode: false))
        #expect(!ModelProfileRules.showsTierPermissionMode(currentValue: "", hubSupportsPermissionMode: false))
        #expect(ModelProfileRules.showsTierPermissionMode(currentValue: "auto", hubSupportsPermissionMode: false))

        let newerHubPurposes = [
            ModelPurpose(id: "assistant", name: "Main Chat", group: "Default", kind: "launcher",
                         override: ModelBinding(), effective: ModelBinding(), revision: 1,
                         fields: ["provider", "model", "effort", "permission_mode"]),
        ]
        #expect(ModelProfileRules.hubSupportsPermissionMode(purposes: newerHubPurposes))
        #expect(ModelProfileRules.showsPurposePermissionMode(
            purposeID: "assistant", currentValue: "", catalogPurpose: newerHubPurposes[0], hubSupportsPermissionMode: true))
        #expect(ModelProfileRules.showsTierPermissionMode(currentValue: "", hubSupportsPermissionMode: true))
        #expect(!ModelProfileRules.showsPurposePermissionMode(
            purposeID: "kb", currentValue: "", catalogPurpose: nil, hubSupportsPermissionMode: true))
    }

    // MARK: - Drift parsing, summarization & confirmation gating

    @Test func parsesDottedCategoryIDsAndDottedLauncherFieldChangesUnambiguously() {
        #expect(ModelProfilesLogic.parseChange("assistant") == .purpose(id: "assistant"))
        #expect(ModelProfilesLogic.parseChange("agent.new") == .purpose(id: "agent.new"))
        #expect(ModelProfilesLogic.parseChange("inbox.triage") == .purpose(id: "inbox.triage"))
        #expect(ModelProfilesLogic.parseChange("agent.delegate") == .purpose(id: "agent.delegate"))
        #expect(ModelProfilesLogic.parseChange("translate") == .purpose(id: "translate"))
        #expect(ModelProfilesLogic.parseChange("gw.small_model") == .launcher(launcher: "gw", field: "small_model"))
        #expect(ModelProfilesLogic.parseChange("relay.example.com.effort") == .launcher(launcher: "relay.example.com", field: "effort"))
        #expect(ModelProfilesLogic.parseChange("custom.unknown_field") == .other(raw: "custom.unknown_field"))
        #expect(ModelProfilesLogic.parseChange("extension.custom", knownPurposeIDs: ["extension.custom"]) == .purpose(id: "extension.custom"))
    }

    @Test func computesApplyDriftAndConfirmationRequirementAccurately() {
        let cleanPerf = ModelProfile(id: "performance", name: "Performance", active: true, changes: [])
        let cleanEcon = ModelProfile(id: "economy", name: "Economy", active: false, changes: [])
        let driftedPerf = ModelProfile(id: "performance", name: "Performance", active: true, changes: ["kb"])
        let driftedEcon = ModelProfile(id: "economy", name: "Economy", active: false, changes: ["assistant"])

        let zeroDrift = ModelProfilesLogic.applyDrift(target: cleanEcon, active: cleanPerf)
        #expect(!zeroDrift.hasDrift)
        #expect(!zeroDrift.hasActiveDrift)
        #expect(zeroDrift.canCaptureActiveFirst)
        #expect(!ModelProfilesLogic.shouldConfirmApply(target: cleanEcon, active: cleanPerf))

        let bothDrifted = ModelProfilesLogic.applyDrift(target: driftedEcon, active: driftedPerf)
        #expect(bothDrifted.targetChanges == ["assistant"])
        #expect(bothDrifted.activeDrift == ["kb"])
        #expect(bothDrifted.hasDrift && bothDrifted.hasActiveDrift && bothDrifted.canCaptureActiveFirst)
        #expect(ModelProfilesLogic.shouldConfirmApply(target: driftedEcon, active: driftedPerf))

        let activeDriftOnly = ModelProfilesLogic.applyDrift(target: cleanEcon, active: driftedPerf)
        #expect(activeDriftOnly.targetChanges.isEmpty)
        #expect(activeDriftOnly.activeDrift == ["kb"])
        #expect(activeDriftOnly.hasDrift && activeDriftOnly.hasActiveDrift && activeDriftOnly.canCaptureActiveFirst)
        #expect(ModelProfilesLogic.shouldConfirmApply(target: cleanEcon, active: driftedPerf))

        let reapplyDriftedActive = ModelProfilesLogic.applyDrift(target: driftedPerf, active: driftedPerf)
        #expect(reapplyDriftedActive.targetChanges == ["kb"])
        #expect(reapplyDriftedActive.activeDrift.isEmpty)
        #expect(reapplyDriftedActive.hasDrift && !reapplyDriftedActive.hasActiveDrift && !reapplyDriftedActive.canCaptureActiveFirst)

        let noActive = ModelProfilesLogic.applyDrift(target: driftedEcon, active: nil)
        #expect(noActive.hasDrift && !noActive.hasActiveDrift && !noActive.canCaptureActiveFirst)
    }

    @Test func describesDriftedPurposesAndLauncherOverridesWithTargetValues() {
        let providers = [ModelProvider(id: "launcher.gw", name: "Team gateway", kind: "launcher", agent: "claude")]
        let purposes = [
            ModelPurpose(id: "assistant", name: "Main Chat", group: "Default", kind: "launcher",
                         override: ModelBinding(), effective: ModelBinding(), revision: 1),
            ModelPurpose(id: "kb", name: "Knowledge", group: "Default", kind: "api",
                         override: ModelBinding(), effective: ModelBinding(), revision: 1),
        ]
        let economy = ModelProfile(
            id: "economy",
            name: "Economy",
            purposes: [
                "assistant": ModelBinding(provider: "launcher.gw", model: "sonnet-4", effort: "high"),
                "kb": ModelBinding(),
            ],
            launchers: ["gw": ModelProfileLauncherModels(smallModel: "", effort: "low")]
        )

        let assistantChange = ModelProfilesLogic.describeChange("assistant", profile: economy, purposes: purposes, providers: providers)
        #expect(assistantChange.label == "Main Chat")
        #expect(assistantChange.target?.contains("Team gateway") == true)
        #expect(assistantChange.target?.contains("sonnet-4") == true)

        let kbChange = ModelProfilesLogic.describeChange("kb", profile: economy, purposes: purposes, providers: providers)
        #expect(kbChange.label == "Knowledge")
        #expect(kbChange.target == String(localized: "Follow default [Model Profiles]"))

        let clearChange = ModelProfilesLogic.describeChange("gw.small_model", profile: economy, purposes: purposes, providers: providers)
        #expect(clearChange.label.contains("Team gateway"))
        #expect(clearChange.target == String(localized: "Clear (use default) [Model Profiles]"))

        let activeOnly = ModelProfilesLogic.describeChange("gw.effort", profile: nil, purposes: purposes, providers: providers)
        #expect(activeOnly.label.contains("Team gateway"))
        #expect(activeOnly.target == nil)
    }

    // MARK: - Draft validation & dirty detection

    @Test func validatesProfileDraftAndAllowsUnchangedLegacyTierModels() {
        var draft = ModelProfileDraft(
            name: "  ",
            description: String(repeating: "a", count: 301),
            purposeOrder: ["assistant"],
            purposes: ["assistant": ModelProfilePurposeDraft(included: true, effort: "bogus", permissionMode: "invalid")],
            tiers: [
                ModelProfileTierDraft(id: "1", name: "BadName", launcher: "", model: "bad model!", speed: "warp"),
                ModelProfileTierDraft(id: "2", name: "fast", launcher: "claude", model: "sonnet-4"),
                ModelProfileTierDraft(id: "3", name: "fast", launcher: "claude", model: "sonnet-4"),
            ]
        )
        let problems = ModelProfilesLogic.draftProblems(draft)
        #expect(problems.count >= 7)

        // Legacy tier model without spaces that fails ModelID stays valid until edited, matching server checkTierModel.
        let legacyProfile = ModelProfile(
            id: "legacy",
            name: "Legacy",
            tiers: ["old": ModelProfileTier(launcher: "claude", model: "legacy?model", speed: "standard")]
        )
        draft = ModelProfilesLogic.profileToDraft(legacyProfile)
        #expect(ModelProfilesLogic.draftProblems(draft).isEmpty)
        #expect(!ModelProfilesLogic.isDraftDirty(draft, original: ModelProfilesLogic.profileToDraft(legacyProfile)))
        draft.tiers[0].model = "still?invalid"
        #expect(!ModelProfilesLogic.draftProblems(draft).isEmpty)
        draft.tiers[0].model = "claude-sonnet-4-5"
        #expect(ModelProfilesLogic.draftProblems(draft).isEmpty)
        #expect(ModelProfilesLogic.isDraftDirty(draft, original: ModelProfilesLogic.profileToDraft(legacyProfile)))
    }

    @Test(arguments: ["minimal", "ultra"])
    func codexEffortSurvivesProfileEditing(_ effort: String) throws {
        let codex = ModelProvider(id: "launcher.work", name: "Work", kind: "launcher", agent: "codex")
        let profile = ModelProfile(
            id: "work",
            name: "Work",
            purposes: ["assistant": ModelBinding(effort: effort)],
            launchers: ["work": ModelProfileLauncherModels(effort: effort)],
            tiers: ["dev": ModelProfileTier(launcher: "work", effort: effort)]
        )
        let resolved = try JSON.decoder.decode([String: ResolvedBinding].self,
                                               from: Data(#"{"assistant":{"provider":"launcher.work"}}"#.utf8))
        var draft = ModelProfilesLogic.profileToDraft(profile)
        #expect(ModelProfilesLogic.draftProblems(draft, providers: [codex], resolvedPurposes: resolved).isEmpty)
        #expect(ModelProfilesLogic.draftProblems(draft).isEmpty)
        let input = ModelProfilesLogic.draftToSaveInput(draft, revision: 4)
        #expect(input.purposes?["assistant"]?.effort == effort)
        #expect(input.launchers?["work"]?.effort == effort)
        #expect(input.tiers?["dev"]?.effort == effort)

        let claude = ModelProvider(id: codex.id, name: "Work", kind: "launcher", agent: "claude")
        #expect(ModelProfilesLogic.draftProblems(draft, providers: [claude], resolvedPurposes: resolved).count == 2)
        draft.purposes["assistant"]?.effort = "arbitrary"
        draft.tiers[0].effort = "arbitrary"
        #expect(ModelProfilesLogic.draftProblems(draft, providers: [codex], resolvedPurposes: resolved).count == 2)
        #expect(ModelProfilesLogic.draftProblems(draft).count == 2)
    }

    @Test func profilePickerUsesCodexFallbackAndKeepsCatalogOrderAndCurrentValue() throws {
        let provider = ModelProvider(id: "launcher.work", name: "Work", kind: "launcher", agent: "codex")
        let agent = ModelProfilesLogic.effortAgent(providerID: provider.id, provider: provider)
        let fallback = ModelProfilesLogic.defaultEffortLevels(agent: agent)
        #expect(ModelConfigurationModel.filteredEffortLevels(for: nil, in: nil, resolved: nil, currentEffort: nil,
                                                             fallbackEfforts: fallback) ==
                ["minimal", "low", "medium", "high", "xhigh", "max", "ultra"])
        let json = #"{"agent":"codex","models":[{"id":"one","default":true,"efforts":["low","ultra"]}]}"#
        let list = try JSON.decoder.decode(LauncherModels.self, from: Data(json.utf8))
        #expect(ModelConfigurationModel.filteredEffortLevels(for: "one", in: list, resolved: nil, currentEffort: "minimal",
                                                             fallbackEfforts: fallback) == ["low", "ultra", "minimal"])
        let claude = ModelProfilesLogic.effortAgent(providerID: "launcher.claude", provider: nil)
        #expect(ModelProfilesLogic.defaultEffortLevels(agent: claude) == ["low", "medium", "high", "xhigh", "max"])
        #expect(ModelProfilesLogic.defaultEffortLevels(agent: nil) == ModelProfilesLogic.defaultEffortLevels(agent: claude))
        let namedCodex = ModelProvider(id: "launcher.codex", name: "Alias", kind: "launcher", agent: "claude")
        #expect(ModelProfilesLogic.effortAgent(providerID: namedCodex.id, provider: namedCodex) == "claude")
        let api = ModelProvider(id: "launcher.api", name: "API", kind: "api", agent: "codex")
        let apiAgent = ModelProfilesLogic.effortAgent(providerID: api.id, provider: api)
        #expect(ModelProfilesLogic.defaultEffortLevels(agent: apiAgent, purposeKind: "api") ==
                ModelProfilesLogic.defaultEffortLevels(agent: claude))
        let messages = ModelProvider(id: "launcher.messages", name: "Messages", kind: "launcher", api: "messages", agent: "codex")
        let messagesAgent = ModelProfilesLogic.effortAgent(providerID: messages.id, provider: messages, purposeKind: "api")
        #expect(ModelProfilesLogic.defaultEffortLevels(agent: messagesAgent, purposeKind: "api") ==
                ModelProfilesLogic.defaultEffortLevels(agent: claude))
    }

    // MARK: - ModelProfilesModel flows via FakeHub

    @Test func olderHub404MarksProfilesUnsupportedWithoutError() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/model-profiles") { _ in throw APIError(status: 404, message: "not found") }
        let model = ModelProfilesModel(deps: .init(api: { hub.client }))
        let result = await model.load()
        #expect(result == nil)
        #expect(model.loaded && model.unsupported && model.catalog == nil && model.error == nil)
    }

    @Test func captureFromCurrentSendsCaptureTrueHandles409ConflictAndRefreshesSyncKey() async throws {
        let hub = FakeHub()
        var revision: Int64 = 4
        var failConflict = true
        var updates = 0
        var capturedBodies: [[String: Any]] = []

        func currentJSON(changes: [String], model: String) -> String {
            #"""
            {
              "revision": \#(revision),
              "active": "performance",
              "profiles": [
                {
                  "id": "performance",
                  "name": "Performance",
                  "description": "Fast models",
                  "active": true,
                  "changes": \#(changes.isEmpty ? "[]" : #"["assistant","gw.small_model"]"#),
                  "purposes": {"assistant": {"provider": "launcher.gw", "model": "\#(model)"}},
                  "tiers": {"strong": {"launcher": "gw", "model": "opus-4", "description": "Hard tasks"}}
                }
              ],
              "events": []
            }
            """#
        }

        hub.on("GET", "/api/v1/model-profiles") { _ in
            Data(currentJSON(changes: ["assistant", "gw.small_model"], model: "old-model").utf8)
        }
        hub.on("PUT", "/api/v1/model-profiles/performance") { req in
            let body = try self.decodeJSON(try #require(req.body))
            capturedBodies.append(body)
            if failConflict {
                failConflict = false
                revision = 5
                throw APIError(status: 409, message: "conflict")
            }
            revision += 1
            return Data(currentJSON(changes: [], model: "live-model").utf8)
        }

        let model = ModelProfilesModel(deps: .init(api: { hub.client }, updated: { updates += 1 }))
        await model.load()
        let initialSync = model.syncKey
        let profile = try #require(model.profile(id: "performance"))

        // First capture hits 409 Conflict -> conflict flag set, error surfaced, syncKey unchanged.
        #expect(await model.capture(profile) == false)
        #expect(model.conflict && model.actionError != nil && model.syncKey == initialSync)
        #expect(capturedBodies.count == 1)
        #expect(Set(capturedBodies[0].keys) == ["revision", "name", "description", "capture", "pin_resolved"])
        #expect(capturedBodies[0]["revision"] as? Int == 4)
        #expect(capturedBodies[0]["capture"] as? Bool == true)
        #expect(capturedBodies[0]["pin_resolved"] as? Bool == true)

        // Reload fetches revision 5, clears conflict, then retry capture succeeds.
        await model.load()
        #expect(!model.conflict && model.catalog?.revision == 5)
        let syncBeforeRetry = model.syncKey
        #expect(await model.capture(try #require(model.profile(id: "performance"))) == true)
        #expect(capturedBodies.count == 2)
        #expect(capturedBodies[1]["revision"] as? Int == 5)
        #expect(capturedBodies[1]["capture"] as? Bool == true)
        #expect(model.catalog?.revision == 6)
        #expect(model.profile(id: "performance")?.changes.isEmpty == true)
        #expect(model.profile(id: "performance")?.purposes["assistant"]?.model == "live-model")
        #expect(model.profile(id: "performance")?.tiers["strong"]?.model == "opus-4")
        #expect(model.syncKey == syncBeforeRetry + 1)
        #expect(updates == 1)
    }

    @Test func captureActiveAndApplyCapturesActiveFirstThenAppliesTarget() async throws {
        let hub = FakeHub()
        var callLog: [String] = []
        var revision: Int64 = 4
        var active = "performance"
        var perfChanges = #"["assistant","gw.small_model"]"#
        var updates = 0

        func snapshot() -> Data {
            let json = #"""
            {
              "revision": \#(revision),
              "active": "\#(active)",
              "profiles": [
                {"id": "performance", "name": "Performance", "description": "Fast models", "active": \#(active == "performance"), "changes": \#(perfChanges), "tiers": {}},
                {"id": "economy", "name": "Economy", "description": "Daily driver", "active": \#(active == "economy"), "changes": \#(active == "economy" ? "[]" : #"["assistant"]"#), "tiers": {}}
              ],
              "events": []
            }
            """#
            return Data(json.utf8)
        }

        hub.on("GET", "/api/v1/model-profiles") { _ in snapshot() }
        hub.on("PUT", "/api/v1/model-profiles/performance") { req in
            let body = try self.decodeJSON(try #require(req.body))
            #expect(body["capture"] as? Bool == true)
            #expect(body["revision"] as? Int == 4)
            #expect(body["name"] as? String == "Performance")
            #expect(body["description"] as? String == "Fast models")
            callLog.append("PUT performance")
            revision += 1
            perfChanges = "[]"
            return snapshot()
        }
        hub.on("POST", "/api/v1/model-profiles/economy/apply") { _ in
            callLog.append("POST economy/apply")
            active = "economy"
            return snapshot()
        }

        let model = ModelProfilesModel(deps: .init(api: { hub.client }, updated: { updates += 1 }))
        await model.load()
        let perf = try #require(model.profile(id: "performance"))
        let econ = try #require(model.profile(id: "economy"))

        let result = await model.captureActiveAndApply(active: perf, target: econ)
        #expect(result == .applied)
        #expect(callLog == ["PUT performance", "POST economy/apply"])
        #expect(model.catalog?.active == "economy")
        #expect(model.profile(id: "performance")?.changes.isEmpty == true)
        #expect(model.actionError == nil && !model.busy)
        #expect(updates == 1)
    }

    @Test func captureActiveAndApplyAbortsApplyWhenCaptureFails() async throws {
        let hub = FakeHub()
        var applyCalled = false
        hub.on("GET", "/api/v1/model-profiles", json: Self.catalogJSON)
        hub.on("PUT", "/api/v1/model-profiles/performance") { _ in
            throw APIError(status: 400, message: "Capture rejected by hub")
        }
        hub.on("POST", "/api/v1/model-profiles/economy/apply") { _ in
            applyCalled = true
            return Data(Self.catalogJSON.utf8)
        }

        let model = ModelProfilesModel(deps: .init(api: { hub.client }))
        await model.load()
        let perf = try #require(model.profile(id: "performance"))
        let econ = try #require(model.profile(id: "economy"))

        let result = await model.captureActiveAndApply(active: perf, target: econ)
        #expect(result == .captureFailed)
        #expect(!applyCalled, "apply must be aborted when capture step fails")
        #expect(model.actionError?.contains("Capture rejected by hub") == true)
        #expect(model.catalog?.active == "performance")
        #expect(!model.busy)
    }

    @Test func captureActiveAndApplyRetainsCapturedStateWhenApplyFails() async throws {
        let hub = FakeHub()
        var updates = 0
        hub.on("GET", "/api/v1/model-profiles", json: Self.catalogJSON)
        hub.on("PUT", "/api/v1/model-profiles/performance") { _ in
            let capturedJSON = #"""
            {
              "revision": 5,
              "active": "performance",
              "profiles": [
                {"id": "performance", "name": "Performance", "description": "Fast models", "active": true, "changes": [], "tiers": {}},
                {"id": "economy", "name": "Economy", "description": "Daily driver", "active": false, "changes": ["assistant"], "tiers": {}}
              ],
              "events": []
            }
            """#
            return Data(capturedJSON.utf8)
        }
        hub.on("POST", "/api/v1/model-profiles/economy/apply") { _ in
            throw APIError(status: 400, message: "Target provider missing")
        }

        let model = ModelProfilesModel(deps: .init(api: { hub.client }, updated: { updates += 1 }))
        await model.load()
        let perf = try #require(model.profile(id: "performance"))
        let econ = try #require(model.profile(id: "economy"))

        let result = await model.captureActiveAndApply(active: perf, target: econ)
        #expect(result == .applyFailedAfterCapture)
        #expect(model.catalog?.revision == 5, "captured revision must be retained even when apply fails")
        #expect(model.profile(id: "performance")?.changes.isEmpty == true, "captured active profile must stay synced")
        #expect(model.actionError?.contains("Performance") == true)
        #expect(model.actionError?.contains("Target provider missing") == true)
        #expect(updates == 1)
    }

    @Test func directApplyRollbackAndSaveRespectManagerOwnerScoping() async throws {
        for (owner, expectedManager) in [(ModelSettingsOwner.defaultAssistant, nil), (.current, "work")] as [(ModelSettingsOwner, String?)] {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/model-profiles", json: Self.catalogJSON)
            hub.on("POST", "/api/v1/model-profiles/economy/apply", json: Self.catalogJSON)
            hub.on("POST", "/api/v1/model-profiles/rollback", json: Self.catalogJSON)
            hub.on("PUT", "/api/v1/model-profiles/economy", json: Self.catalogJSON)

            let model = ModelProfilesModel(deps: .init(api: { hub.client.showing("work") }))
            model.owner = owner
            await model.load()
            #expect(await model.apply(id: "economy"))
            #expect(await model.rollback())
            #expect(await model.save(id: "economy", input: ModelProfileSaveInput(revision: 4, name: "Economy")))
            #expect(hub.requests.count == 4)
            #expect(hub.requests.allSatisfy { $0.headers[APIClient.managerHeader] == expectedManager })
        }
    }

    @Test func saveConflictPreservesConflictStateAndSurfacesAdjacentError() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/model-profiles", json: Self.catalogJSON)
        hub.on("PUT", "/api/v1/model-profiles/economy") { _ in
            throw APIError(status: 409, message: "conflict")
        }
        let model = ModelProfilesModel(deps: .init(api: { hub.client }))
        await model.load()
        let saved = await model.save(id: "economy", input: ModelProfileSaveInput(revision: 4, name: "Economy v2"))
        #expect(!saved)
        #expect(model.conflict)
        #expect(model.displayedError != nil)
        #expect(!model.busy)

        await model.load()
        #expect(!model.conflict && model.error == nil)
    }

    @Test func resolvedBindingsDecodeForPurposesAndTiersAndEnrichSummaries() throws {
        let json = #"""
        {
          "id": "perf",
          "name": "Performance",
          "purposes": {"assistant": {}},
          "purposes_resolved": {
            "assistant": {
              "provider": "launcher.codex",
              "provider_name": "Codex",
              "model": "gpt-6.2-sol",
              "model_name": "GPT-6.2 Sol",
              "effort": "high",
              "origin_label": "Codex local config (~/.codex/config.toml)"
            }
          },
          "tiers": {"core": {"launcher": "codex"}},
          "tiers_resolved": {
            "core": {
              "provider": "launcher.codex",
              "provider_name": "Codex",
              "model": "gpt-6.2-sol",
              "model_name": "GPT-6.2 Sol",
              "effort": "medium"
            }
          }
        }
        """#
        let profile = try JSON.decoder.decode(ModelProfile.self, from: Data(json.utf8))
        #expect(profile.purposesResolved["assistant"]?.model == "gpt-6.2-sol")
        #expect(profile.tiersResolved["core"]?.effort == "medium")

        let providers = [ModelProvider(id: "launcher.codex", name: "Codex", kind: "launcher")]
        let purposeSummary = ModelProfilesLogic.purposeSummary(ModelBinding(), providers: providers, resolved: profile.purposesResolved["assistant"])
        #expect(purposeSummary.contains("Codex"))
        #expect(purposeSummary.contains("GPT-6.2 Sol (gpt-6.2-sol)"))
        let tierSummary = ModelProfilesLogic.tierRunsSummary(ModelProfileTier(launcher: "codex"), providers: providers, resolved: profile.tiersResolved["core"])
        #expect(tierSummary.contains("Codex"))
        #expect(tierSummary.contains("GPT-6.2 Sol (gpt-6.2-sol)"))
    }

    @Test func suggestIDAndValidationEnforceRules() {
        #expect(ModelProfilesLogic.suggestProfileID(from: "Work Fast", existingIDs: []) == "work-fast")
        #expect(ModelProfilesLogic.suggestProfileID(from: "Work Fast", existingIDs: ["work-fast"]) == "work-fast-2")
        #expect(ModelProfilesLogic.suggestProfileID(from: "极速方案", existingIDs: ["profile-1"]) == "profile-2")
        #expect(ModelProfilesLogic.suggestProfileID(from: "rollback", existingIDs: []) == "rollback-2")
        let reservedID = ModelProfilesLogic.validateNewProfile(name: "Rollback", id: "rollback", description: "", existingIDs: [])
        #expect(!reservedID.ok && reservedID.idError != nil)

        let valid = ModelProfilesLogic.validateNewProfile(name: "Daily", id: "daily", description: "Everyday", existingIDs: ["economy"])
        #expect(valid.ok)
        let dup = ModelProfilesLogic.validateNewProfile(name: "Daily", id: "economy", description: "", existingIDs: ["economy"])
        #expect(!dup.ok && dup.idError != nil)
        let badID = ModelProfilesLogic.validateNewProfile(name: "Daily", id: "Invalid ID", description: "", existingIDs: [])
        #expect(!badID.ok && badID.idError != nil)
    }

    @Test func createDeactivateDeleteAndSaveAndApplyLifecycle() async throws {
        let hub = FakeHub()
        var currentCatalog = Self.catalogJSON
        hub.on("GET", "/api/v1/model-profiles") { _ in Data(currentCatalog.utf8) }
        hub.on("PUT", "/api/v1/model-profiles/custom-one") { req in
            let body = try self.decodeJSON(try #require(req.body))
            #expect(body["capture"] as? Bool == true)
            #expect(body["pin_resolved"] as? Bool == true)
            currentCatalog = #"{"revision":5,"active":"performance","profiles":[{"id":"performance","name":"Performance","active":true,"changes":[],"purposes":{},"tiers":{}},{"id":"custom-one","name":"Custom One","active":false,"changes":[],"purposes":{},"tiers":{}}],"events":[]}"#
            return Data(currentCatalog.utf8)
        }
        hub.on("POST", "/api/v1/model-profiles/deactivate") { _ in
            currentCatalog = #"{"revision":6,"profiles":[{"id":"performance","name":"Performance","active":false,"changes":[],"purposes":{},"tiers":{}},{"id":"custom-one","name":"Custom One","active":false,"changes":[],"purposes":{},"tiers":{}}],"events":[]}"#
            return Data(currentCatalog.utf8)
        }
        var failDeleteConflict = true
        hub.on("DELETE", "/api/v1/model-profiles/custom-one") { req in
            #expect(req.query["revision"] == "6")
            if failDeleteConflict {
                throw APIError(status: 409, message: "conflict")
            }
            currentCatalog = #"{"revision":7,"profiles":[{"id":"performance","name":"Performance","active":false,"changes":[],"purposes":{},"tiers":{}}],"events":[]}"#
            return Data(currentCatalog.utf8)
        }
        hub.on("PUT", "/api/v1/model-profiles/performance") { _ in
            Data(#"{"revision":8,"active":"performance","profiles":[{"id":"performance","name":"Performance v2","active":true,"changes":[],"purposes":{},"tiers":{}}],"events":[]}"#.utf8)
        }
        var failApply = true
        hub.on("POST", "/api/v1/model-profiles/performance/apply") { _ in
            if failApply {
                throw APIError(status: 500, message: "apply failed")
            }
            return Data(#"{"revision":9,"active":"performance","profiles":[{"id":"performance","name":"Performance v2","active":true,"changes":[],"purposes":{},"tiers":{}}],"events":[]}"#.utf8)
        }

        let model = ModelProfilesModel(deps: .init(api: { hub.client }))
        await model.load()
        #expect(await model.create(id: "custom-one", name: "Custom One", description: ""))
        #expect(model.catalog?.revision == 5)
        #expect(await model.deactivate())
        #expect(model.activeProfile == nil)
        #expect(!(await model.delete(id: "custom-one")))
        #expect(model.conflict)
        failDeleteConflict = false
        #expect(await model.delete(id: "custom-one"))
        #expect(model.catalog?.revision == 7)

        let saveFailApply = await model.saveAndApply(id: "performance", input: ModelProfileSaveInput(revision: 7, name: "Performance v2"))
        #expect(saveFailApply == .applyFailedAfterSave)
        #expect(model.displayedError?.contains("apply failed") == true)
        #expect(model.catalog?.revision == 8)

        failApply = false
        let saveApplyOK = await model.saveAndApply(id: "performance", input: ModelProfileSaveInput(revision: 8, name: "Performance v2"))
        #expect(saveApplyOK == .applied)
        #expect(model.catalog?.revision == 9)
    }

    @Test func customNamedAgyLauncherPassesOrchestratorDraftValidationWhileClaudeFails() {
        let providers = [
            ModelProvider(id: "launcher.claude", name: "Claude", kind: "launcher", agent: "claude"),
            ModelProvider(id: "launcher.work-antigravity", name: "Antigravity Work", kind: "launcher", agent: "agy"),
        ]
        let validDraft = ModelProfileDraft(
            name: "Custom Agy Orch",
            purposeOrder: ["agent.new"],
            purposes: [
                "agent.new": ModelProfilePurposeDraft(
                    included: true,
                    provider: "launcher.work-antigravity",
                    model: "gemini-pro-orchestrator-neon",
                    orchestrator: OrchestratorConfig(planner: "gemini-4-neon-xhigh", executor: "gemini-4-hydrogen-medium")
                ),
            ],
            tiers: [
                ModelProfileTierDraft(
                    id: "tier-1",
                    name: "orch",
                    launcher: "work-antigravity",
                    model: "gemini-pro-orchestrator-neon",
                    description: "Orch tier",
                    orchestrator: OrchestratorConfig(planner: "gemini-4-neon-xhigh")
                ),
            ]
        )
        #expect(ModelProfilesLogic.draftProblems(validDraft, providers: providers).isEmpty)

        var badPurposeDraft = validDraft
        badPurposeDraft.purposes["agent.new"]?.provider = "launcher.claude"
        #expect(!ModelProfilesLogic.draftProblems(badPurposeDraft, providers: providers).isEmpty)

        var badTierDraft = validDraft
        badTierDraft.tiers[0].launcher = "claude"
        #expect(!ModelProfilesLogic.draftProblems(badTierDraft, providers: providers).isEmpty)
    }
}
