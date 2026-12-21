import Foundation
import Testing
@testable import Persona
import PersonaWire

/// New Agent's model: the launcher's list as the hub sends it and what a start sends (docs/assistant/model-config.md「Choosing a model for a new Agent」).
@MainActor struct LauncherModelChoiceTests {
    private func list(_ json: String) throws -> LauncherModels {
        try JSON.decoder.decode(LauncherModels.self, from: Data(json.utf8))
    }

    private var claude: LauncherModels {
        get throws {
            try list("""
            {"agent":"claude","models":[
              {"id":"default","name":"Default (recommended)","resolved":"claude-opus-5-5","default":true,"efforts":["low","medium","high","xhigh","max"]},
              {"id":"opus","name":"Opus 5.5","resolved":"claude-opus-5-5","efforts":["low","medium","high","xhigh","max"]},
              {"id":"haiku","name":"Haiku 5.5","resolved":"claude-haiku-5-5"},
              {"id":"gateway/glm-5.3","name":"glm-5.3","description":"From gateway","efforts":["low","medium","high"]}
            ]}
            """)
        }
    }

    @Test func decodesWhatTheHubSends() throws {
        let l = try claude
        #expect(l.agent == "claude" && l.locked == nil && l.models.count == 4)
        #expect(l.models[0].isDefault && l.models[0].resolved == "claude-opus-5-5")
        #expect(!l.models[2].isDefault && l.models[2].efforts == nil)
        // Only id is required: a newer CLI's entry without a name still lists.
        let bare = try list(#"{"agent":"codex","models":[{"id":"model-a","default_effort":"medium"}],"locked":"fixed"}"#)
        #expect(bare.models[0].name == "model-a" && bare.models[0].defaultEffort == "medium" && bare.locked == "fixed")
    }

    @Test func foldedAliasesSelectTheirRowWithoutRewritingTheSavedPick() throws {
        let folded = try list(#"{"agent":"claude","models":[{"id":"default","name":"Default","default":true,"resolved":"claude-opus-5-5"},{"id":"claude-opus-5-5","name":"Opus 5.5","aliases":["opus","fable","sonnet","haiku"],"efforts":["low","high"]},{"id":"kiro/claude-opus-5-5","name":"Opus 5.5 (kiro)"}]}"#)
        #expect(folded.models[1].aliases == ["opus", "fable", "sonnet", "haiku"])
        var c = LauncherModelChoice(list: folded, picked: "sonnet", configured: "opus")
        #expect(c.selected?.id == "claude-opus-5-5")
        #expect(c.unlisted == nil && c.typed == nil, "a folded alias is listed, not a typed model")
        #expect(c.sent == "sonnet", "restoring a pick does not silently rewrite it")
        #expect(c.title == "Opus 5.5" && c.efforts == ["low", "high"])
        c.picked = ""
        #expect(c.efforts == ["low", "high"], "a configured alias inherits the folded row's efforts")
        #expect(c.customModelID("fable") == nil && c.customProblem("opus") == nil)
        #expect(c.matching("haiku").map(\.id) == ["claude-opus-5-5"])
        c.picked = "claude-opus-5-5"
        #expect(c.sent == "claude-opus-5-5", "a deliberate row pick uses the canonical ID")

        // Exact row IDs win over another row's alias, however synthetic the collision.
        let collision = LauncherModels(agent: "claude", models: [
            AgentModel(id: "claude-opus-5-5", name: "Folded", aliases: ["sonnet"]),
            AgentModel(id: "sonnet", name: "Exact"),
        ], locked: nil, machine: nil)
        #expect(LauncherModelChoice(list: collision, picked: "sonnet").selected?.name == "Exact")

        let oldHub = try list(#"{"agent":"claude","models":[{"id":"opus","name":"Opus"}]}"#)
        #expect(oldHub.models[0].aliases == nil)
        #expect(LauncherModelChoice(list: oldHub, picked: "opus").selected?.id == "opus")
    }

    @Test func theDefaultSendsNoModel() throws {
        var c = LauncherModelChoice(list: try claude)
        #expect(c.canPick && c.sent == nil && c.title == "默认" && c.detail == "claude-opus-5-5")
        #expect(c.choices.map(\.id) == ["opus", "haiku", "gateway/glm-5.3"])
        c.picked = "gateway/glm-5.3"
        #expect(c.sent == "gateway/glm-5.3" && c.title == "GLM 5.3" && c.detail == "gateway/glm-5.3")
        c.picked = "opus"
        #expect(c.detail == "opus → claude-opus-5-5")
        c.picked = "default" // the default entry picked by id is still no model
        #expect(c.sent == nil)
        c.picked = "gone" // a pick the list doesn't have: typed (#1644), it goes as it is
        #expect(c.sent == "gone" && c.typed == "gone" && c.title == "gone" && c.detail == "手动输入的模型 ID")
        c.picked = "two words" // not a model ID: never sent
        #expect(c.sent == nil && c.typed == nil && c.title == "默认")
    }

    @Test func aLockedLauncherSendsNothing() throws {
        var l = try claude
        l.locked = "启动器固定了模型参数，不能覆盖具体模型"
        let c = LauncherModelChoice(list: l, picked: "opus")
        #expect(!c.canPick && c.sent == nil)
        #expect(!LauncherModelChoice(list: LauncherModels(agent: "traex", models: [])).canPick)
    }

    @Test func effortsFollowTheModelThatRuns() throws {
        var c = LauncherModelChoice(list: try claude)
        #expect(c.efforts == ["low", "medium", "high", "xhigh", "max"]) // the default's
        c.picked = "haiku"
        #expect(c.efforts == [])
        c.picked = "gateway/glm-5.3"
        #expect(c.efforts == ["low", "medium", "high"])
        // Model Settings' model runs when nothing is picked.
        c.picked = ""
        c.configured = "gateway/glm-5.3"
        #expect(c.efforts == ["low", "medium", "high"] && c.detail == "模型配置：gateway/glm-5.3")
        c.configured = "not-listed"
        #expect(c.efforts == nil)
    }

    @Test func searchMatchesNameIdResolvedAndDescription() throws {
        let c = LauncherModelChoice(list: try claude)
        #expect(c.matching("").count == 3)
        #expect(c.matching("GLM").map(\.id) == ["gateway/glm-5.3"])
        #expect(c.matching("haiku-5").map(\.id) == ["haiku"])
        #expect(c.matching("from gateway").map(\.id) == ["gateway/glm-5.3"])
        #expect(c.matching("nothing").isEmpty)
    }

    /// Model Settings (#943): an id the list lacks can be used, the current unlisted one stays shown, and Default names what is
    /// inherited.
    @Test func modelConfigurationTakesIdsTheListLacks() throws {
        var c = LauncherModelChoice(list: try claude, configured: "model-chat", configuredLabel: "继承")
        #expect(c.defaultDetail == "继承：model-chat")
        #expect(c.customModelID("  my-gateway/model-x ") == "my-gateway/model-x")
        #expect(c.customModelID("opus") == nil) // listed: pick its row
        #expect(c.customModelID("two words") == nil && c.customModelID("") == nil)
        // The hub's rule (#1644): what it would refuse isn't offered, and says why.
        #expect(c.customModelID("-x") == nil && c.customModelID("a$b") == nil && c.customModelID("~vendor/model-latest") == "~vendor/model-latest")
        #expect(c.customProblem("a$b") == ModelID.Problem.character("$").text)
        #expect(c.customProblem("opus") == nil && c.customProblem("  ") == nil && c.customProblem("ok-id") == nil)
        c.picked = "my-gateway/model-x"
        #expect(c.unlisted == "my-gateway/model-x" && c.typed == "my-gateway/model-x")
        c.picked = "opus"
        #expect(c.unlisted == nil)
        let decoded = try list(#"{"agent":"claude","machine":"desk","models":[]}"#)
        #expect(decoded.machine == "desk")
    }

    @Test func gptNamesDoNotChangeIDsOrCustomAliases() throws {
        let raw = "gpt-6.1-sol"
        let l = try list("""
        {"agent":"codex","models":[
          {"id":"gpt-6.1","name":"GPT-6.1","default":true},
          {"id":"gpt-6.1-sol","name":"GPT-6.1-Sol"},
          {"id":"gpt-6.1-mini","name":"我的日常模型"},
          {"id":"custom-alias","name":"gpt-6.1-sol","resolved":"gpt-6.1-sol"},
          {"id":"gpt-6.1-codex"},
          {"id":"glm-5.3","name":"GLM 5.3"}
        ]}
        """)
        var c = LauncherModelChoice(list: l, picked: raw)
        #expect(c.title == "GPT-6.1 Sol")
        #expect(c.selected?.displayName == SessionModes.modelName(raw))
        #expect(c.selected?.id == raw && c.selected?.name == "GPT-6.1-Sol")
        #expect(c.sent == raw && c.detail == raw)
        #expect(l.models[2].displayName == "我的日常模型")
        #expect(l.models[3].displayName == "gpt-6.1-sol") // explicit alias, not a raw id
        #expect(l.models[4].displayName == "GPT-6.1 Codex")
        #expect(l.models[5].displayName == "GLM 5.3")
        let customDefault = AgentModel(id: "custom-model", name: "gpt-6.1-sol", isDefault: true)
        #expect(LauncherModelChoice(list: LauncherModels(agent: "codex", models: [customDefault])).defaultDetail == "gpt-6.1-sol")
        #expect(c.matching("6.1 Sol").contains { $0.id == raw })
        #expect(c.matching("GPT-6.1 Sol").contains { $0.id == raw })
        c.picked = ""
        #expect(c.title == "默认" && c.sent == nil && c.defaultDetail == "GPT-6.1")
        c.configured = raw
        #expect(c.defaultDetail == "模型配置：GPT-6.1 Sol" && c.configured == raw)
        c.picked = "not-listed" // typed for Codex (#1644)
        #expect(c.title == "not-listed" && c.unlisted == "not-listed" && c.sent == "not-listed")
        let request = APIClient.StartRequest(machineID: "example-box", cwd: "/code", launcher: "codex", model: raw)
        let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(request)) as? [String: Any]
        #expect(body?["model"] as? String == raw)
        let encoded = try JSONSerialization.jsonObject(with: JSONEncoder().encode(l)) as? [String: Any]
        let entries = encoded?["models"] as? [[String: Any]]
        #expect(entries?[1]["id"] as? String == raw)
        #expect(entries?[1]["name"] as? String == "GPT-6.1-Sol")
    }

    /// #1644: Claude Code and Codex take any model ID, so an empty list still lets one be typed; the IDs typed before
    /// come after the agent's own, with no efforts known (every level stays offered); a locked launcher sends none.
    @Test func typedModelIDs() throws {
        let l = try list("""
        {"agent":"claude","models":[
          {"id":"default","name":"Default","default":true,"efforts":["low","high"]},
          {"id":"opus","name":"Opus 5.5","efforts":["low","high"]},
          {"id":"vendor/model-x","name":"vendor/model-x","description":"A model ID you used before","custom":true},
          {"id":"~vendor/model-latest","name":"~vendor/model-latest","custom":true}
        ]}
        """)
        var c = LauncherModelChoice(list: l)
        #expect(c.takesTyped && c.canPick)
        #expect(c.remembered.map(\.id) == ["vendor/model-x", "~vendor/model-latest"])
        #expect(c.choices.map(\.id) == ["opus", "vendor/model-x", "~vendor/model-latest"])
        c.picked = "vendor/model-x"
        #expect(c.sent == "vendor/model-x" && c.typed == nil && c.efforts == nil && c.detail == "手动输入的模型 ID")
        c.picked = "glm-5" // typed, unlisted
        #expect(c.sent == "glm-5" && c.efforts == nil)
        c.picked = "opus"
        #expect(c.efforts == ["low", "high"])

        let empty = LauncherModelChoice(list: LauncherModels(agent: "claude", models: []), picked: "glm-5")
        #expect(empty.canPick && empty.sent == "glm-5" && empty.remembered.isEmpty)
        #expect(LauncherModelChoice(list: LauncherModels(agent: "codex", models: [])).canPick)
        // Another agent (TRAE CLI, a runtime) takes no model: no row, nothing sent.
        let traex = LauncherModelChoice(list: LauncherModels(agent: "traex", models: []), picked: "glm-5")
        #expect(!traex.canPick && !traex.takesTyped && traex.sent == nil)
        var locked = l
        locked.locked = "启动器固定了模型参数"
        let lc = LauncherModelChoice(list: locked, picked: "glm-5")
        #expect(!lc.canPick && !lc.takesTyped && lc.sent == nil)
        #expect(!LauncherModelChoice(list: LauncherModels(agent: "claude", models: [], locked: "fixed")).canPick)
        // The locked row stays where a model could otherwise be picked or typed, an empty list too.
        #expect(lc.showsLocked)
        #expect(LauncherModelChoice(list: LauncherModels(agent: "claude", models: [], locked: "fixed")).showsLocked)
        #expect(LauncherModelChoice(list: LauncherModels(agent: "codex", models: [], locked: "fixed")).showsLocked)
        #expect(!LauncherModelChoice(list: LauncherModels(agent: "traex", models: [], locked: "fixed")).showsLocked)
        #expect(!LauncherModelChoice(list: LauncherModels(agent: "claude", models: [])).showsLocked)
    }

    @Test func ompTakesAStartModelEvenWithoutCatalogEntries() {
        let empty = LauncherModels(agent: "omp", models: [], supportsStartModel: true)
        var choice = LauncherModelChoice(list: empty, startLauncher: Launcher(name: "omp", agent: "omp"), startsInOmpModelHost: true)
        #expect(choice.canPick && choice.takesTyped && choice.sent == nil)
        for id in ["opus", "openai/gpt-5.2"] {
            choice.picked = id
            #expect(choice.typed == id && choice.sent == id)
        }
        choice.picked = "two words"
        #expect(choice.sent == nil)
        choice.list.models = [AgentModel(id: "listed-model", name: "Listed")]
        choice.picked = "listed-model"
        #expect(choice.sent == "listed-model")
        choice.picked = ""
        #expect(choice.sent == nil)

        for advertised in [nil, false] as [Bool?] {
            choice.list.supportsStartModel = advertised
            choice.picked = "listed-model"
            #expect(!choice.startAllowsModel && !choice.canPick && choice.sent == nil)
        }
        choice.list.supportsStartModel = true
        choice.list.locked = "fixed"
        choice.picked = "other"
        #expect(choice.showsLocked && !choice.startAllowsModel && !choice.takesTyped && choice.sent == nil)
        choice.list.supportsStartModel = nil
        #expect(choice.showsLocked && !choice.canPick && choice.sent == nil)
        choice.startsInOmpModelHost = false
        #expect(!choice.showsLocked)
        let wrapper = Launcher(name: "my-wrapper", agentType: "omp")
        for agent in ["omp", "claude"] {
            let blocked = LauncherModelChoice(list: LauncherModels(agent: agent, models: [], supportsStartModel: true),
                                              picked: "unlisted", startLauncher: wrapper, startsInOmpModelHost: true)
            #expect(!blocked.canPick && !blocked.takesTyped && blocked.sent == nil)
        }
        #expect(!empty.takesTypedModel)
    }

    @Test func aRegisteredOmpRuntimeKeepsItsOwnListedModelsAndPermissions() {
        let runtime = Launcher(name: "omp", agent: "omp", source: "omp-provider", permissionModes: ["default", "bypassPermissions"])
        let listed = AgentModel(id: "runtime-model", name: "Runtime model", efforts: ["high"])
        var choice = LauncherModelChoice(list: LauncherModels(agent: "omp", models: [listed]), picked: listed.id, startLauncher: runtime)
        #expect(!runtime.startsOmp && choice.canPick && !choice.takesTyped && choice.sent == listed.id)
        #expect(StartModes.modes(for: runtime).map(\.id) == ["bypassPermissions"])
        #expect(StartModes.efforts(known: choice.efforts, for: runtime).map(\.id) == ["high"])
        choice.picked = "anything-else"
        #expect(choice.sent == nil)
    }

    @Test func ompStartsWithItsOwnPermissionAndEffort() {
        let omp = Launcher(name: "omp", agent: "omp")
        #expect(omp.startsOmp && Launcher(name: "omp").startsOmp)
        for source in ["", "path", "zshrc", "builtin"] {
            #expect(Launcher(name: "omp", agent: "omp", source: source).startsOmp)
        }
        for source in ["persona", "runtime", "paseo"] {
            #expect(!Launcher(name: "omp", agent: "omp", source: source).startsOmp)
        }
        #expect(!Launcher(name: "my-wrapper", agent: "omp").startsOmp)
        #expect(!Launcher(name: "omp", agentType: "claude").startsOmp)
        #expect(StartModes.limited(omp) && StartModes.modes(for: omp).isEmpty)
        #expect(StartModes.sent("plan", for: omp) == nil)
        #expect(StartModes.efforts(known: nil, for: omp).isEmpty)
        #expect(StartModes.efforts(known: ["high"], for: omp).isEmpty)
    }

    @Test func ompModelFollowsTheWorkspaceHostOrMachinesDefaultHost() throws {
        let data = Data(#"{"id":"box","name":"Box","kind":"local","online":true,"engine":"herdr-both","engine_hosts":["herdr","herdr-core","orca"],"engine_default":"herdr-core"}"#.utf8)
        var machine = try JSON.decoder.decode(Machine.self, from: data)
        #expect(machine.defaultStartHost == "herdr-core")
        var choice = LauncherModelChoice(list: LauncherModels(agent: "omp", models: [], supportsStartModel: true),
                                         picked: "vendor/model", startLauncher: Launcher(name: "omp", agent: "omp"))
        for host in [nil, "herdr-core", "orca", "tern", "paseo", "herdr"] as [String?] {
            choice.startsInOmpModelHost = machine.supportsOmpStartModel(host: host)
            let allowed = host == "herdr" || host == "orca"
            #expect(choice.canPick == allowed)
            #expect(choice.sent == (allowed ? "vendor/model" : nil))
        }
        machine.engineDefault = "herdr"
        #expect(machine.defaultStartHost == "herdr")
        #expect(machine.supportsOmpStartModel(host: nil) && !machine.supportsOmpStartModel(host: "herdr-core"))
        machine.engineDefault = "orca"
        #expect(machine.supportsOmpStartModel(host: nil) && machine.supportsOmpStartModel(host: "orca"))
        machine.engineHosts = []
        #expect(machine.defaultStartHost == nil)
        #expect(!machine.supportsOmpStartModel(host: "herdr") && !machine.supportsOmpStartModel(host: "orca") && !machine.supportsOmpStartModel(host: nil))
        machine.engineHosts = nil
        machine.engineDefault = nil
        #expect(machine.supportsOmpStartModel(host: nil))
        machine.engine = .orca
        #expect(machine.supportsOmpStartModel(host: nil) && machine.supportsOmpStartModel(host: "orca") && !machine.supportsOmpStartModel(host: "herdr"))
    }

    @Test func aStartCarriesThePick() throws {
        let req = APIClient.StartRequest(machineID: "box", cwd: "/code", launcher: "claude", model: "opus")
        let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(req)) as? [String: Any]
        #expect(body?["model"] as? String == "opus")
        let none = try JSONSerialization.jsonObject(with: JSONEncoder().encode(APIClient.StartRequest(machineID: "box", cwd: "/code", launcher: "claude"))) as? [String: Any]
        #expect(none?["model"] == nil)
    }

    @Test func customChoiceSuggestsValidSlugForInvalidTypedInput() {
        let choice = LauncherModelChoice(
            list: LauncherModels(
                agent: "codex",
                models: [
                    AgentModel(id: "gpt-6.2-sol", name: "GPT-6.2 Sol"),
                    AgentModel(id: "codex-mini-latest", name: "Codex Mini"),
                ],
                supportsStartModel: true
            ),
            picked: "",
            startLauncher: Launcher(name: "codex", agent: "codex")
        )
        #expect(choice.suggestedCustomID("GPT-6.2 Sol") == "gpt-6.2-sol")
        #expect(choice.suggestedCustomID("Codex Mini") == "codex-mini-latest")
        #expect(choice.suggestedCustomID("gpt-6.2-sol") == nil)
        #expect(choice.suggestedCustomID("a;b") == nil)
    }

    @Test func concreteDefaultModelStaysSelectableAndCanBePinned() throws {
        let codex = try list("""
        {"agent":"codex","models":[
          {"id":"gpt-6.1","name":"GPT-6.1","default":true,"efforts":["low","medium","high"]},
          {"id":"gpt-6.1-sol","name":"GPT-6.1-Sol","efforts":["high"]},
          {"id":"vendor/custom-default","name":"vendor/custom-default","default":true,"custom":true}
        ]}
        """)
        var c = LauncherModelChoice(list: codex)
        #expect(c.choices.map(\.id) == ["gpt-6.1", "gpt-6.1-sol", "vendor/custom-default"])
        #expect(c.hasCatalogModels)
        #expect(c.isCurrentDefault(codex.models[0]))
        #expect(!c.isCurrentDefault(codex.models[1]))
        #expect(!c.isCurrentDefault(codex.models[2]), "custom models do not get the current-default badge")

        // Follow-default: picked == "" sends nil and displays Default + what runs.
        #expect(c.picked.isEmpty && c.selected == nil && c.sent == nil)
        #expect(c.title == "默认" && c.detail == "GPT-6.1" && c.efforts == ["low", "medium", "high"])

        // Explicitly pinning the launcher's current default keeps its concrete ID in sent and visually distinguishes it.
        c.picked = "gpt-6.1"
        #expect(c.selected?.id == "gpt-6.1")
        #expect(c.sent == "gpt-6.1")
        #expect(c.title == "GPT-6.1" && c.detail == "gpt-6.1")
        #expect(c.unlisted == nil && c.typed == nil)
        #expect(c.efforts == ["low", "medium", "high"])

        // Search finds the concrete default model by both raw ID and formatted display name, and never offers it as unlisted.
        #expect(c.matching("").map(\.id) == ["gpt-6.1", "gpt-6.1-sol", "vendor/custom-default"])
        #expect(c.matching("gpt-6.1").map(\.id) == ["gpt-6.1", "gpt-6.1-sol"])
        #expect(c.matching("GPT-6.1").map(\.id) == ["gpt-6.1", "gpt-6.1-sol"])
        #expect(c.customModelID("gpt-6.1") == nil)

        // Switching back to follow-default clears sent back to nil.
        c.picked = ""
        #expect(c.sent == nil && c.selected == nil && c.title == "默认" && c.detail == "GPT-6.1")

        // A catalog with only a single concrete default model still counts as having catalog models.
        let single = LauncherModels(agent: "codex", models: [AgentModel(id: "gpt-6.1", name: "GPT-6.1", isDefault: true)])
        let singleChoice = LauncherModelChoice(list: single, picked: "gpt-6.1")
        #expect(singleChoice.choices.map(\.id) == ["gpt-6.1"] && singleChoice.hasCatalogModels && singleChoice.sent == "gpt-6.1")

        // A locked launcher still blocks sending a pinned concrete default model.
        var locked = codex
        locked.locked = "fixed"
        let lockedChoice = LauncherModelChoice(list: locked, picked: "gpt-6.1")
        #expect(!lockedChoice.canPick && lockedChoice.sent == nil)
    }

    @Test func concreteDefaultPinningWorksWithPresetsAndModelSettings() throws {
        let codex = try list("""
        {"agent":"codex","models":[
          {"id":"gpt-6.1","name":"GPT-6.1","default":true,"efforts":["low","medium","high"]},
          {"id":"gpt-6.1-sol","name":"GPT-6.1-Sol","efforts":["high"]}
        ]}
        """)
        // Model Settings sets another model: follow-default uses it, while explicitly pinning the launcher default overrides it.
        var configured = LauncherModelChoice(list: codex, configured: "gpt-6.1-sol")
        #expect(configured.sent == nil && configured.detail == "模型配置：GPT-6.1 Sol" && configured.efforts == ["high"])
        configured.picked = "gpt-6.1"
        #expect(configured.sent == "gpt-6.1" && configured.title == "GPT-6.1" && configured.detail == "gpt-6.1")
        #expect(configured.efforts == ["low", "medium", "high"])

        // Model Settings inherits/matches the launcher's current default: follow-default stays nil, explicit pin sends concrete ID.
        var inherited = LauncherModelChoice(list: codex, configured: "gpt-6.1", configuredLabel: "继承")
        #expect(inherited.sent == nil && inherited.detail == "继承：GPT-6.1")
        inherited.picked = "gpt-6.1"
        #expect(inherited.sent == "gpt-6.1" && inherited.title == "GPT-6.1" && inherited.detail == "gpt-6.1")

        // A preset choosing a concrete default sends its concrete ID whether or not presetDefault is set.
        let presetConcrete = LauncherModelChoice(list: codex, picked: "gpt-6.1", configured: "gpt-6.1-sol", presetDefault: true)
        #expect(presetConcrete.sent == "gpt-6.1")

        // Claude Code's synthetic `default` placeholder stays out of choices and collapses to nil unless overriding Model Settings or chosen by a preset.
        let claudeList = try claude
        #expect(!LauncherModelChoice(list: claudeList).isCurrentDefault(claudeList.models[0]))
        #expect(LauncherModelChoice(list: claudeList, picked: "default").sent == nil)
        #expect(LauncherModelChoice(list: claudeList, picked: "default", configured: "model-chat").sent == "default")
        #expect(LauncherModelChoice(list: claudeList, picked: "default", presetDefault: true).sent == "default")

        // A catalog carrying both a synthetic `default` placeholder and a concrete default model keeps only the concrete row pickable.
        let mixed = try list("""
        {"agent":"claude","models":[
          {"id":"default","name":"Follow Default","default":true},
          {"id":"claude-sonnet","name":"Claude Sonnet","default":true,"efforts":["low","high"]},
          {"id":"claude-opus","name":"Claude Opus"}
        ]}
        """)
        var mixedChoice = LauncherModelChoice(list: mixed)
        #expect(mixedChoice.choices.map(\.id) == ["claude-sonnet", "claude-opus"])
        #expect(mixedChoice.defaultModel?.id == "claude-sonnet")
        #expect(mixedChoice.defaultDetail == "Claude Sonnet")
        #expect(mixedChoice.sent == nil)
        mixedChoice.picked = "claude-sonnet"
        #expect(mixedChoice.sent == "claude-sonnet" && mixedChoice.title == "Claude Sonnet" && mixedChoice.detail == "claude-sonnet")

        // A synthetic `default` placeholder with no resolved model does not repeat "Default" as its own detail.
        let placeholderOnly = LauncherModels(agent: "claude", models: [AgentModel(id: "default", name: "Default", isDefault: true)])
        let placeholderChoice = LauncherModelChoice(list: placeholderOnly)
        #expect(placeholderChoice.defaultDetail == nil && !placeholderChoice.hasCatalogModels && placeholderChoice.choices.isEmpty)
    }

    @Test func serverSuppliedEffortRuleAndOptionsRenderDirectlyWithoutAgentDerivation() throws {
        let cursorList = try list("""
        {"agent":"cursor","effort_rule":"listed","models":[
          {"id":"auto","name":"Auto","default":true},
          {
            "id":"gpt-5.3-codex",
            "name":"Codex 5.3",
            "default_effort":"high",
            "effort_options":[
              {"id":"minimal","model":"gpt-5.3-codex-minimal"},
              {"id":"low","model":"gpt-5.3-codex-low"},
              {"id":"medium","model":"gpt-5.3-codex"},
              {"id":"high","model":"gpt-5.3-codex-high"},
              {"id":"xhigh","model":"gpt-5.3-codex-xhigh"}
            ],
            "efforts":["minimal","low","medium","high","xhigh"],
            "effort_models":{
              "minimal":"gpt-5.3-codex-minimal",
              "low":"gpt-5.3-codex-low",
              "medium":"gpt-5.3-codex",
              "high":"gpt-5.3-codex-high",
              "xhigh":"gpt-5.3-codex-xhigh"
            },
            "aliases":["gpt-5.3-codex-minimal","gpt-5.3-codex-low","gpt-5.3-codex-high","gpt-5.3-codex-xhigh"]
          }
        ]}
        """)
        let launcher = Launcher(name: "cursor", agent: "cursor")
        var choice = LauncherModelChoice(list: cursorList, startLauncher: launcher)
        #expect(choice.effortRule == "listed")
        // Default model "auto" has no effort_options and effort_rule is "listed": no effort levels offered.
        #expect(StartModes.efforts(known: choice.efforts, for: launcher, rule: choice.effortRule, serverSupplied: choice.hasServerEffortOptions).isEmpty)

        // Picking a model with effort_options renders every server-supplied level verbatim (including "minimal").
        choice.picked = "gpt-5.3-codex"
        #expect(choice.hasServerEffortOptions)
        #expect(StartModes.efforts(known: choice.efforts, for: launcher, rule: choice.effortRule, serverSupplied: choice.hasServerEffortOptions).map(\.id) == ["minimal", "low", "medium", "high", "xhigh"])
        #expect(choice.selected?.modelID(forEffort: "medium") == "gpt-5.3-codex")
        #expect(choice.selected?.modelID(forEffort: "xhigh") == "gpt-5.3-codex-xhigh")

        // Unlisted typed model under effort_rule == "listed" offers no efforts rather than falling back to Claude's 5 levels.
        choice.picked = "typed-unlisted"
        #expect(StartModes.efforts(known: choice.efforts, for: launcher, rule: choice.effortRule, serverSupplied: choice.hasServerEffortOptions).isEmpty)

        // ModelConfigurationModel also honors effort_options and effort_rule == "listed".
        #expect(ModelConfigurationModel.filteredEffortLevels(for: "gpt-5.3-codex", in: cursorList, resolved: nil, currentEffort: nil) == ["minimal", "low", "medium", "high", "xhigh"])
        #expect(ModelConfigurationModel.filteredEffortLevels(for: "auto", in: cursorList, resolved: nil, currentEffort: nil) == [])
    }
}
