import Foundation
import PersonaWire
import SwiftUI
import Testing
#if canImport(UIKit)
import UIKit
#endif
@testable import Persona

/// Wave7-1c: Apple driver descriptor wire contract, closed-enum unknown degradation,
/// built-in descriptor alignment, brand/avatar convergence, and unified takeover capability.
struct DriverDescriptorTests {
    private static func session(_ fields: String, status: String = "idle", state: String = "idle") throws -> Session {
        let json = #"{"machine_id":"m","session_id":"s1","title":"t","cwd":"/w","status":"\#(status)","state":"\#(state)"\#(fields)}"#
        return try JSON.decoder.decode(Session.self, from: Data(json.utf8))
    }

    // MARK: - Wire decoding & unknown-enum tolerance

    @Test func olderLauncherWithoutDriverDecodesNilAndPreservesLegacyFields() throws {
        let raw = """
        {
          "name": "claude",
          "base_url": "",
          "model": "",
          "agent": "claude",
          "prompt_optional": false,
          "run_here": true,
          "permission_modes": ["default","acceptEdits","plan","auto","bypassPermissions"],
          "assistant": true,
          "display_name": "Claude Code"
        }
        """
        let launcher = try JSON.decoder.decode(Launcher.self, from: Data(raw.utf8))
        #expect(launcher.driver == nil)
        #expect(launcher.name == "claude")
        #expect(launcher.isClaude && !launcher.isCodex && !launcher.isTraex)
        #expect(launcher.runHere == true && launcher.assistant == true)
        #expect(launcher.permissionModes?.count == 5)
        #expect(launcher.title == "Claude Code")

        // Malformed driver object never drops the launcher itself.
        let malformed = try JSON.decoder.decode(
            Launcher.self,
            from: Data(#"{"name":"codex","agent":"codex","driver":"not-an-object"}"#.utf8)
        )
        #expect(malformed.name == "codex" && malformed.driver == nil && malformed.isCodex)
    }

    @Test func futureDriverWireDecodesUnknownEnumsAndIgnoresUnknownFields() throws {
        let futureJSON = """
        {
          "version": 2,
          "family": "future-driver",
          "protocol": "runtime-sock",
          "ext_id": "ext.future",
          "runtime_id": "rt-9",
          "display_name": "Future Agent",
          "aliases": ["future", "future-cli"],
          "icon": {"kind": "builtin", "key": "future"},
          "brand": {"accent": "#4F46E5", "glyph": "F"},
          "search_terms": ["nextgen"],
          "permission_modes": ["default", "plan", "future-mode"],
          "chat_permission_modes": ["acceptEdits", "future-chat-mode"],
          "inbox_permission_modes": ["default", "future-inbox-mode"],
          "effort_levels": ["low", "high", "future-effort"],
          "default_effort": "future-effort",
          "allow_auto_effort": true,
          "mode_mapping": {
            "permission": {"plan": "read-only", "future-mode": "future-argv"},
            "effort": {"high": "HIGH", "future-effort": "FUTURE"}
          },
          "uses": {"interactive_session": true, "model_invocation": true},
          "dispatch": {"headless": true},
          "runtime": {
            "wire_protocols": ["openai_responses", "quantum_wire"],
            "effort_via": "quantum_flag",
            "live_switch": ["model"],
            "resume_across_channel": true,
            "model_families": ["future"],
            "managed": true
          },
          "behaviors": {
            "run_here": true,
            "transcript_kinds": ["codex-rollout", "future-store"]
          },
          "takeover": {"supported": true, "kind": "driver"},
          "origin_attestation": {"inbox_policy": true, "attestation": "future-attest"},
          "guest_isolation": true,
          "package": {"kind": "future-pkg", "name": "future-driver", "version": "1.2.3"},
          "unknown_future_capability": {"quantum": true},
          "extension_only_field": 42
        }
        """

        let d = try JSON.decoder.decode(DriverDescriptorWire.self, from: Data(futureJSON.utf8))
        #expect(d.version == 2)
        #expect(d.family == .unknown("future-driver") && d.family?.isKnown == false)
        #expect(d.protocol == .unknown("runtime-sock") && d.protocol?.isKnown == false)
        #expect(d.extID == "ext.future" && d.runtimeID == "rt-9")
        #expect(d.displayName == "Future Agent")
        #expect(d.aliases == ["future", "future-cli"])
        #expect(d.icon == DriverIconWire(kind: .builtin, key: "future"))
        #expect(d.brand == DriverBrandWire(accent: "#4F46E5", glyph: "F"))
        #expect(d.searchTerms == ["nextgen"])

        // Known vocabulary tokens survive; unknown tokens collapse explicitly to .unknown(String).
        #expect(d.permissionModes == [.default, .plan, .unknown("future-mode")])
        #expect(d.knownPermissionModes == [.default, .plan])
        #expect(d.chatPermissionModes == [.acceptEdits, .unknown("future-chat-mode")])
        #expect(d.inboxPermissionModes == [.default, .unknown("future-inbox-mode")])
        #expect(d.effortLevels == [.low, .high, .unknown("future-effort")])
        #expect(d.knownEffortLevels == [.low, .high])
        #expect(d.defaultEffort == .unknown("future-effort"))
        #expect(d.allowAutoEffort == true)

        #expect(d.modeMapping?.permission?[.plan] == "read-only")
        #expect(d.modeMapping?.permission?[.unknown("future-mode")] == "future-argv")
        #expect(d.modeMapping?.effort?[.high] == "HIGH")
        #expect(d.modeMapping?.effort?[.unknown("future-effort")] == "FUTURE")

        #expect(d.uses?.interactiveSession == true && d.uses?.modelInvocation == true)
        #expect(d.dispatch?.headless == true)
        #expect(d.runtime?.wireProtocols == [.openaiResponses, .unknown("quantum_wire")])
        #expect(d.runtime?.effortVia == .unknown("quantum_flag"))
        #expect(d.behaviors?.runHere == true)
        #expect(d.behaviors?.transcriptKinds == [.codexRollout, .unknown("future-store")])
        #expect(d.takeover == DriverTakeoverWire(supported: true, kind: .driver))
        #expect(d.originAttestation?.inboxPolicy == true)
        #expect(d.originAttestation?.attestation == .unknown("future-attest"))
        #expect(d.guestIsolation == true)
        #expect(d.package?.kind == .unknown("future-pkg"))

        // Round-trip preserves unknown enum tokens without loss.
        let encoded = try JSONEncoder().encode(d)
        let decoded = try JSON.decoder.decode(DriverDescriptorWire.self, from: encoded)
        #expect(decoded == d)

        // Unknown takeover kind decodes to .unknown(String).
        let oddTakeover = try JSON.decoder.decode(
            DriverTakeoverWire.self,
            from: Data(#"{"supported":true,"kind":"mesh-teleport"}"#.utf8)
        )
        #expect(oddTakeover.supported && oddTakeover.kind == .unknown("mesh-teleport"))
    }

    @Test func launcherWithDriverRoundTripsAndOmitsNilDriver() throws {
        let traex = Launcher(name: "traex", agent: "traex", driver: DriverDescriptorBuiltins.traex)
        let raw = try JSONEncoder().encode(traex)
        let decoded = try JSON.decoder.decode(Launcher.self, from: raw)
        #expect(decoded.driver?.family == .traex)
        #expect(decoded.driver?.displayName == "TRAE CLI")
        #expect(decoded.driver?.refusesStartPermissionModes == true)

        let zero = try JSONEncoder().encode(DriverDescriptorWire())
        #expect(String(decoding: zero, as: UTF8.self) == "{}")
    }

    // MARK: - Alignment with the four server built-in descriptors

    @Test func builtinDescriptorsAlignWithServerTruthTable() {
        #expect(DriverDescriptorBuiltins.all.map(\.family) == [.claude, .codex, .agy, .traex])

        let claude = DriverDescriptorBuiltins.claude
        #expect(claude.protocol == .cli && claude.displayName == "Claude Code")
        #expect(claude.aliases == ["claude-code", "claudecode"])
        #expect(claude.icon == DriverIconWire(kind: .builtin, key: "claude"))
        #expect(claude.permissionModes == [.default, .acceptEdits, .plan, .auto, .bypassPermissions])
        #expect(claude.inboxPermissionModes == [.default, .acceptEdits, .auto, .bypassPermissions])
        #expect(claude.effortLevels == [.low, .medium, .high, .xhigh, .max])
        #expect(claude.allowAutoEffort == true)
        #expect(claude.behaviors?.runHere == true)
        #expect(claude.takeover == DriverTakeoverWire(supported: true, kind: .claude))

        let codex = DriverDescriptorBuiltins.codex
        #expect(codex.protocol == .appServer && codex.displayName == "Codex")
        #expect(codex.aliases == ["codex-cli", "codexcli"])
        #expect(codex.icon == DriverIconWire(kind: .builtin, key: "codex"))
        #expect(codex.effortLevels == [.minimal, .low, .medium, .high, .xhigh, .max, .ultra])
        #expect(codex.allowAutoEffort == true)
        #expect(codex.behaviors?.firstMessageDirectStart == true)
        #expect(codex.behaviors?.runHere == true)
        #expect(codex.takeover == DriverTakeoverWire(supported: true, kind: .codex))

        let agy = DriverDescriptorBuiltins.agy
        #expect(agy.protocol == .acp && agy.displayName == "Antigravity")
        #expect(agy.aliases == ["antigravity"])
        #expect(agy.icon == DriverIconWire(kind: .builtin, key: "agy"))
        #expect(agy.inboxPermissionModes == [.default, .acceptEdits, .bypassPermissions])
        #expect(agy.effortLevels == [.low, .medium, .high, .xhigh, .max])
        #expect(agy.allowAutoEffort == false)
        #expect(agy.dispatch?.companion == true && agy.dispatch?.needsAssistantBackend == true)
        #expect(agy.takeover == nil)

        let traex = DriverDescriptorBuiltins.traex
        #expect(traex.protocol == .cli && traex.displayName == "TRAE CLI")
        #expect(traex.aliases == ["traecli", "trae-cli", "trae_cli"])
        #expect(traex.icon == DriverIconWire(kind: .builtin, key: "traex"))
        #expect(traex.permissionModes == nil && traex.refusesStartPermissionModes == true)
        #expect(traex.chatPermissionModes == [.default, .acceptEdits, .plan, .auto, .bypassPermissions])
        #expect(traex.effortLevels == [.minimal, .low, .medium, .high, .xhigh, .max, .ultra])
        #expect(traex.allowAutoEffort == false)
        #expect(traex.uses?.modelInvocation == false && traex.behaviors?.modelRun == false)
        #expect(traex.takeover == nil)
    }

    // MARK: - Alias folding & resolveDriver

    @Test func resolveDriverPrefersWireDescriptorAndFoldsAliases() {
        // Alias folding matches all four built-ins without a wire descriptor.
        #expect(resolveDriver(agent: "Claude-Code").family == .claude)
        #expect(resolveDriver(agent: "CODEX_CLI").family == .codex)
        #expect(resolveDriver(agent: "Antigravity").family == .agy)
        #expect(resolveDriver(agent: "trae-cli").family == .traex)
        #expect(resolveDriver(agent: "trae_cli").family == .traex)
        #expect(resolveDriver(agent: "TraeCLI").family == .traex)

        // Wire descriptor takes precedence over agent string and keeps unknown families explicit.
        let future = DriverDescriptorWire(
            family: .unknown("future-driver"),
            displayName: "Future Agent",
            aliases: ["future-cli"],
            icon: DriverIconWire(kind: .builtin, key: "future"),
            brand: DriverBrandWire(glyph: "F"),
            behaviors: DriverBehaviorsWire(runHere: true)
        )
        let resolved = resolveDriver(descriptor: future, agent: "claude", defaultToClaudeWhenEmpty: true)
        #expect(resolved.family == .unknown("future-driver"))
        #expect(!resolved.isClaude && !resolved.isCodex && !resolved.isTraex && !resolved.isKnownFamily)
        #expect(resolved.displayName == "Future Agent")
        #expect(resolved.brandAsset == nil)
        #expect(resolved.behaviors?.runHere == true)

        // Empty agent defaults to Claude only when requested (Session compatibility).
        #expect(resolveDriver(agent: nil, defaultToClaudeWhenEmpty: true).isClaude)
        #expect(resolveDriver(agent: nil, defaultToClaudeWhenEmpty: false).family == .unknown(""))

        // Codex source kinds win over legacy agent strings.
        #expect(resolveDriver(agent: "claude", sourceKind: "codex_history", defaultToClaudeWhenEmpty: true).isCodex)
        #expect(resolveDriver(agent: nil, sourceKind: "codex_app_server", defaultToClaudeWhenEmpty: true).isCodex)
    }

    // MARK: - Brand, Avatar & Titles

    @Test func brandAndAvatarConsumeDescriptorAndDegradeUnknownDriversToLetterTile() {
        let claudeLauncher = Launcher(name: "claude", agent: "claude", driver: DriverDescriptorBuiltins.claude)
        #expect(AgentKind(launcher: claudeLauncher).brand == Theme.Brand.claude)
        #expect(CodingAgentIdentity(launcher: claudeLauncher).brand == Theme.Brand.claude)

        let futureDescriptor = DriverDescriptorWire(
            family: .unknown("future-driver"),
            displayName: "Future Agent",
            aliases: ["future-cli"],
            icon: DriverIconWire(kind: .builtin, key: "future")
        )
        let futureLauncher = Launcher(name: "future-cli", agent: "future-driver", driver: futureDescriptor)
        #expect(futureLauncher.title == "Future Agent")
        let futureMark = AgentKind(launcher: futureLauncher)
        #expect(futureMark.brand == nil && futureMark.name == "Future Agent" && futureMark.letter == "F")

        let futureAvatar = CodingAgentIdentity(launcher: futureLauncher, model: "gpt-5.4")
        #expect(futureAvatar.brand == nil && futureAvatar.name == "Future Agent" && futureAvatar.letter == "F")

        let customGlyphDescriptor = DriverDescriptorWire(
            family: .unknown("acme-agent"),
            displayName: "Acme Runner",
            icon: DriverIconWire(kind: .extension, path: "assets/acme.svg"),
            brand: DriverBrandWire(glyph: "X")
        )
        let glyphAvatar = CodingAgentIdentity(descriptor: customGlyphDescriptor)
        #expect(glyphAvatar.brand == nil && glyphAvatar.name == "Acme Runner" && glyphAvatar.letter == "X")

        // Custom launcher alias keeps its own name even when its driver descriptor is present.
        let aliasLauncher = Launcher(name: "team-cli", agent: "traex", driver: DriverDescriptorBuiltins.traex)
        #expect(aliasLauncher.title == "team-cli")
    }

    // MARK: - Core behaviors (StartModes, SessionModes, NodeMenu, Rewind, InteractionText)

    @Test func startModesAndNodeMenuConsumeDescriptorCapabilitiesWithLegacyFallback() {
        // Descriptor with refuses_start_permission_modes disables start modes & efforts.
        let futureRefusing = Launcher(
            name: "ro-agent",
            agent: "ro-agent",
            driver: DriverDescriptorWire(
                family: .unknown("ro-agent"),
                refusesStartPermissionModes: true
            )
        )
        #expect(StartModes.modes(for: futureRefusing).isEmpty)
        #expect(StartModes.efforts(known: ["low", "high"], for: futureRefusing).isEmpty)

        // Descriptor with partial vocabulary filters unknown enum tokens safely.
        let futurePartial = Launcher(
            name: "next-agent",
            agent: "next-agent",
            driver: DriverDescriptorWire(
                family: .unknown("next-agent"),
                permissionModes: [.default, .plan, .unknown("future-mode")],
                effortLevels: [.low, .high, .unknown("warp")],
                behaviors: DriverBehaviorsWire(runHere: true)
            )
        )
        #expect(StartModes.modes(for: futurePartial).map(\.id) == ["default", "plan"])
        #expect(StartModes.sent("plan", for: futurePartial) == "plan")
        #expect(StartModes.sent("future-mode", for: futurePartial) == nil)
        #expect(StartModes.efforts(known: nil, for: futurePartial).map(\.id) == ["low", "high"])
        #expect(NodeMenu.launchableHere(futurePartial))

        // Explicit per-launcher runHere=false overrides descriptor runHere=true.
        var blockedHere = futurePartial
        blockedHere.runHere = false
        #expect(!NodeMenu.launchableHere(blockedHere))

        // SessionModes recognizes Antigravity aliases via resolvedDriver.isAgy.
        let agyAlias = try! Self.session(#","agent":"antigravity","capabilities":{"read":true,"send":true,"modes":true}"#)
        #expect(agyAlias.isAgy)
        #expect(SessionModes.switchableModes(agyAlias).contains(where: { $0.id == SessionModes.ModeID.bypass }))
        #expect(SessionModes.confirmation(agyAlias, to: SessionModes.ModeID.bypass) == nil)
        #expect(SessionModes.bypassUnavailable(agyAlias) == nil)
    }

    @Test func rewindAndInteractionTextRespectDriverAliases() throws {
        // Claude alias still passes legacy Rewind gate; non-Claude stays blocked.
        let claudeAlias = try Self.session(#","agent":"claude-code""#)
        #expect(claudeAlias.isClaude)
        #expect(Rewind.block(claudeAlias) == "")
        let unknownDriver = try Self.session(#","agent":"future-driver""#)
        #expect(Rewind.block(unknownDriver) == String(localized: "Claude only"))

        // Codex async question route accepts codex aliases via resolvedDriver.isCodex.
        let codexSession = try Self.session(
            #","agent":"codex-cli","capabilities":{"read":true,"send":true,"approve":false,"answer_questions":true}"#
        )
        #expect(codexSession.isCodex && codexSession.resumeCommand == "codex resume")
        let interactionJSON = """
        {
          "id": "ix-1",
          "machine_id": "m",
          "session_id": "s1",
          "cwd": "/w",
          "kind": "question",
          "tool_name": "request_user_input_async",
          "agent": "codex-cli",
          "questions": [{"question": "Proceed?", "multi_select": false, "options": []}]
        }
        """
        let interaction = try JSON.decoder.decode(Interaction.self, from: Data(interactionJSON.utf8))
        #expect(interaction.resolvedDriver.isCodex)
        #expect(interaction.canAnswer(session: codexSession))
    }

    // MARK: - Unified TakeoverCapability (w7-f5)

    @Test func unifiedTakeoverAlignsCodexAndClaudeAndPreventsCrossOptIn() throws {
        // Codex session with takeover capability.
        let codex = try Self.session(
            #","agent":"codex","source_kind":"codex_history","capabilities":{"read":true,"send":false,"takeover":{"running":true,"can_resume":true,"app_owned":true}}"#
        )
        let codexCap = try #require(codex.takeoverCapability)
        #expect(codexCap.kind == .codex && codexCap.running && codexCap.canResume && codexCap.appOwned)
        #expect(codexCap.isExecutable && codexCap.supportsContinuation)
        #expect(codex.offersTakeover && codex.offersTakeoverContinuation)

        // Claude session with claude_takeover capability.
        let claude = try Self.session(
            #","agent":"claude","source_kind":"claude_cli","capabilities":{"read":true,"send":false,"claude_takeover":{"running":true,"can_resume":true}}"#
        )
        let claudeCap = try #require(claude.takeoverCapability)
        #expect(claudeCap.kind == .claude && claudeCap.running && claudeCap.canResume)
        #expect(claudeCap.isExecutable && !claudeCap.supportsContinuation)
        #expect(claude.offersTakeover && !claude.offersTakeoverContinuation)

        // Legacy Codex takeover block MUST NOT opt in to Claude takeover.
        let claudeWithLegacyCodexTakeover = try Self.session(
            #","agent":"claude","source_kind":"claude_cli","capabilities":{"read":true,"send":false,"takeover":{"running":true,"can_resume":true}}"#
        )
        #expect(claudeWithLegacyCodexTakeover.takeoverCapability == nil)
        #expect(!claudeWithLegacyCodexTakeover.offersTakeover && !claudeWithLegacyCodexTakeover.offersTakeoverContinuation)

        // Non-takeover driver (traex / unknown) never advertises takeover.
        let traex = try Self.session(
            #","agent":"traex","capabilities":{"read":true,"send":false,"takeover":{"running":true,"can_resume":true}}"#
        )
        #expect(traex.takeoverCapability == nil && !traex.offersTakeover)

        // Extension/unknown takeover kinds degrade safely without claiming executable routes.
        let caps = try JSON.decoder.decode(
            SessionCapabilities.self,
            from: Data(#"{"read":true,"send":false,"takeover":{"running":false,"can_resume":true}}"#.utf8)
        )
        let driverTakeover = resolveDriver(
            descriptor: DriverDescriptorWire(
                family: .unknown("ext/foo"),
                takeover: DriverTakeoverWire(supported: true, kind: .driver)
            )
        )
        let extCap = try #require(caps.resolvedTakeover(for: driverTakeover))
        #expect(extCap.kind == .driver && !extCap.isExecutable && !extCap.supportsContinuation)

        let unknownTakeover = resolveDriver(
            descriptor: DriverDescriptorWire(
                family: .unknown("ext/bar"),
                takeover: DriverTakeoverWire(supported: true, kind: .unknown("warp"))
            )
        )
        #expect(caps.resolvedTakeover(for: unknownTakeover) == nil)
    }

    @Test @MainActor func claudeTakeoverAPIUsesExpectedPathAndBody() async throws {
        let hub = FakeHub()
        let path = "/api/v1/machines/mac%20one/claude/sid%2F1/takeover"
        hub.on("GET", path, json: #"{"running":true,"can_resume":true,"token":"claude-token"}"#)
        hub.on("POST", path, json: #"{"session":{"machine_id":"m","session_id":"sid/1","title":"Claude","cwd":"/work","status":"working"}}"#)
        var api = hub.client
        api.group = "work"

        let info = try await api.claudeTakeoverInfo(machine: "mac one", session: "sid/1")
        #expect(info.running && info.canResume && info.token == "claude-token")

        let adopted = try await api.claudeTakeover(machine: "mac one", session: "sid/1", token: "claude-token", confirmStop: true)
        #expect(adopted.group == "work" && adopted.key.group == "work")
        let req = try #require(hub.sent("POST", path).first)
        let body = try #require(req.body)
        let json = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
        #expect(json["token"] as? String == "claude-token")
        #expect(json["confirm_stop"] as? Bool == true)
    }

    #if os(iOS)
    /// Renders built-in drivers alongside unknown/extension drivers in Light and Dark mode on the iOS simulator
    /// to verify `AgentMark`, `CodingAgentAvatar`, and letter-block degradation without clipping.
    /// Screenshots are opt-in and written only when `PERSONA_SHOTS` is set.
    @Test @MainActor func visualShowcaseRendersBuiltinAndUnknownDriversInLightAndDark() async throws {
        let launchers: [Launcher] = [
            Launcher(name: "claude", agent: "claude", driver: DriverDescriptorBuiltins.claude),
            Launcher(name: "codex", agent: "codex", driver: DriverDescriptorBuiltins.codex),
            Launcher(name: "agy", agent: "agy", driver: DriverDescriptorBuiltins.agy),
            Launcher(name: "traex", agent: "traex", driver: DriverDescriptorBuiltins.traex),
            Launcher(
                name: "future-cli",
                agent: "future-driver",
                driver: DriverDescriptorWire(
                    family: .unknown("future-driver"),
                    displayName: "Future Agent",
                    aliases: ["future-cli"],
                    icon: DriverIconWire(kind: .builtin, key: "future"),
                    permissionModes: [.default, .plan, .unknown("future-mode")],
                    effortLevels: [.low, .high, .unknown("warp")]
                )
            ),
            Launcher(
                name: "acme",
                agent: "acme-agent",
                driver: DriverDescriptorWire(
                    family: .unknown("acme-agent"),
                    displayName: "Acme Runner",
                    icon: DriverIconWire(kind: .extension, path: "assets/acme.svg"),
                    brand: DriverBrandWire(glyph: "X")
                )
            ),
        ]

        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        for (schemeName, scheme, style) in [
            ("light", ColorScheme.light, UIUserInterfaceStyle.light),
            ("dark", ColorScheme.dark, UIUserInterfaceStyle.dark),
        ] {
            let window = UIWindow(windowScene: scene)
            window.frame = CGRect(x: 0, y: 0, width: 390, height: 680)
            let view = VStack(alignment: .leading, spacing: Theme.Space.m) {
                Text("Driver Descriptors")
                    .font(Theme.Font.title)
                Text("Built-in marks & unknown driver fallback")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                ForEach(launchers) { launcher in
                    let mark = AgentKind(launcher: launcher)
                    let avatar = CodingAgentAvatarModel(launcher: launcher, engine: launcher.resolvedDriver.isKnownFamily ? .herdr : .custom("ext"))
                    let modeCount = StartModes.modes(for: launcher).count
                    HStack(spacing: Theme.Space.m) {
                        CodingAgentAvatar(model: avatar, side: Theme.Size.iconL, ringColor: Theme.card)
                        AgentMark(kind: mark, side: Theme.Size.markM)
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(launcher.title)
                                .font(Theme.Font.bodyStrong)
                                .lineLimit(1)
                            Text("\(launcher.resolvedDriver.family.rawValue) · \(modeCount) modes")
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 0)
                        if mark.brand == nil {
                            Chip(text: "Fallback", look: .tint(Theme.accent))
                        }
                    }
                    .padding(Theme.Space.m)
                    .background(Theme.card, in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
                }
                Spacer(minLength: 0)
            }
            .padding(Theme.Space.page)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(Theme.pageBackground)
            .environment(\.colorScheme, scheme)

            window.rootViewController = UIHostingController(rootView: view)
            window.overrideUserInterfaceStyle = style
            window.backgroundColor = .systemBackground
            window.isHidden = false
            window.layoutIfNeeded()
            try await Task.sleep(for: .milliseconds(150))

            if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
                }
                try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
                let out = URL(fileURLWithPath: dir).appendingPathComponent("w7-1c-drivers-\(schemeName).png")
                try #require(image.pngData()).write(to: out)
            }
            window.isHidden = true
        }
    }
    #endif
}
