import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Linked model and thinking effort fields and plain object lists in extension settings (#26266, #27904): the rules of
/// the web's lib/extension-model-fields.ts, the `object_lists=1` opt-in, and the object-list draft (default rows, an
/// explicit `[]`, Restore defaults, a launcher change that clears what no longer applies).
@MainActor
struct ExtensionModelFieldsTests {
    private static func catalog(_ json: String) -> LauncherModels {
        try! JSON.decoder.decode(LauncherModels.self, from: Data(json.utf8))
    }

    private static let claudeJSON = #"{"agent":"claude","model_policy":"passthrough","models":[{"id":"default","name":"Default (recommended)","resolved":"claude-opus-5-5","default":true,"efforts":["low","medium","high","xhigh","max"]},{"id":"opus","name":"Opus 5.5","resolved":"claude-opus-5-5","efforts":["low","medium","high","xhigh","max"]},{"id":"sonnet","name":"Sonnet 5.5","resolved":"claude-sonnet-5-5","aliases":["sonnet-latest"],"efforts":["low","medium","high","max"]},{"id":"haiku","name":"Haiku 5.5"},{"id":"typed-one","name":"typed-one","custom":true}]}"#
    private static let codexJSON = #"{"agent":"codex","model_policy":"fixed","models":[{"id":"gpt-5.5","name":"GPT-5.5","default":true,"efforts":["low","medium","high","xhigh"],"default_effort":"medium"},{"id":"gpt-5.5-mini","name":"GPT-5.5-Mini","efforts":["low","medium","high"]}]}"#
    private static let claude = catalog(claudeJSON)
    private static let codex = catalog(codexJSON)

    private static let rowFields: [ExtensionField] = [
        ExtensionField(name: "target", type: "string"),
        ExtensionField(name: "launcher", type: "string", format: "launcher"),
        ExtensionField(name: "model", type: "string", format: "model", launcherField: "launcher"),
        ExtensionField(name: "effort", type: "string", format: "effort", modelField: "model"),
    ]

    private static func detail(configJSON: String = #"{"agent_launcher":"claude","agent_model":"sonnet"}"#,
                               defaultRowsJSON: String? = #"[{"target":"team-room","launcher":"claude","model":"sonnet"}]"#,
                               required: Bool = false) -> String {
        let defaults = defaultRowsJSON.map { #""default": \#($0), "# } ?? ""
        return #"""
        {
          "id": "example-model-routing",
          "name": "Example Routing",
          "kind": "connectors",
          "status": "running",
          "source": "installed",
          "enabled": true,
          "form": {"fields": [
            {"name": "agent_launcher", "type": "string", "format": "launcher", "title": "Launcher"},
            {"name": "agent_machine", "type": "string", "format": "machine", "title": "Computer"},
            {"name": "agent_model", "type": "string", "format": "model", "launcher_field": "agent_launcher", "machine_field": "agent_machine", "title": "Model"},
            {"name": "agent_effort", "type": "string", "format": "effort", "model_field": "agent_model", "title": "Thinking effort"},
            {"name": "routes", "type": "array", "title": "Per-chat routing", "max_items": 3, \#(defaults)"required": \#(required),
             "items": {"type": "object", "fields": [
               {"name": "target", "type": "string", "title": "Chat"},
               {"name": "launcher", "type": "string", "format": "launcher", "title": "Launcher"},
               {"name": "model", "type": "string", "format": "model", "launcher_field": "launcher", "title": "Model"},
               {"name": "effort", "type": "string", "format": "effort", "model_field": "model", "title": "Thinking effort"},
               {"name": "weight", "type": "integer", "title": "Weight"}
             ]}}
          ]},
          "config": \#(configJSON),
          "secrets": [],
          "permissions": []
        }
        """#
    }

    // MARK: Decoding

    @Test func fieldsAndCatalogsDecodeTheNewKeys() throws {
        let d = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(Self.detail().utf8))
        let model = try #require(d.form.first { $0.name == "agent_model" })
        #expect(model.launcherField == "agent_launcher" && model.machineField == "agent_machine" && model.picksModel)
        let effort = try #require(d.form.first { $0.name == "agent_effort" })
        #expect(effort.modelField == "agent_model" && effort.picksEffort && !effort.picksModel)
        let routes = try #require(d.form.first { $0.name == "routes" })
        #expect(routes.isObjectList && !routes.isEntryList)
        #expect(routes.items?.fields?[2].launcherField == "launcher")
        #expect(routes.default?.array?.count == 1)
        // A model field without its launcher sibling, or with choices of its own, is plain text.
        #expect(!ExtensionField(name: "m", type: "string", format: "model").picksModel)
        #expect(!ExtensionField(name: "e", type: "string", format: "effort").picksEffort)
        // An object list with a per-entry secret is an entry list, not a plain one.
        #expect(!ExtensionField(name: "a", type: "array", items: ExtensionItems(type: "object", fields: Self.rowFields),
                                secret: ExtensionEntrySecret(name: "k", title: "K")).isObjectList)

        #expect(Self.claude.modelPolicy == "passthrough" && !Self.claude.isFixedModelPolicy)
        #expect(Self.codex.modelPolicy == "fixed" && Self.codex.isFixedModelPolicy)
        // An older hub says no policy: fixed when the launcher locks its model or the agent takes no typed ID.
        #expect(!Self.catalog(#"{"agent":"claude","models":[]}"#).isFixedModelPolicy)
        #expect(Self.catalog(#"{"agent":"claude","models":[],"locked":"fixed by its launcher"}"#).isFixedModelPolicy)
        #expect(Self.catalog(#"{"agent":"paseo","models":[]}"#).isFixedModelPolicy)
        // An empty policy is an absent one.
        #expect(!Self.catalog(#"{"agent":"claude","model_policy":"","models":[]}"#).isFixedModelPolicy)
        #expect(Self.catalog(#"{"agent":"paseo","model_policy":"","models":[]}"#).isFixedModelPolicy)
        // An older hub's field without the new keys stays a text field.
        let old = try JSON.decoder.decode(ExtensionField.self, from: Data(#"{"name":"agent_model","type":"string","format":"model","title":"Model"}"#.utf8))
        #expect(old.launcherField == nil && old.machineField == nil && !old.picksModel)
        let oldEffort = try JSON.decoder.decode(ExtensionField.self, from: Data(#"{"name":"agent_effort","type":"string","format":"effort"}"#.utf8))
        #expect(oldEffort.modelField == nil && !oldEffort.picksEffort)
    }

    // MARK: Models

    @Test func choicesLabelsAndLookups() {
        #expect(ExtensionModelFields.choices(Self.claude).map(\.id) == ["opus", "sonnet", "haiku"])
        let opus = ExtensionModelFields.findModel(Self.claude, "opus")
        #expect(opus.map(ExtensionModelFields.label) == "Opus 5.5 (opus)")
        // As the web's labels: a name that is only the id is the id as people read it, a list's own name loses its
        // context-window qualifier, and a name that reads as the id is not said twice.
        #expect(ExtensionModelFields.label(AgentModel(id: "synth-alpha", name: "synth-alpha")) == "Synth Alpha (synth-alpha)")
        #expect(ExtensionModelFields.label(AgentModel(id: "gateway/model-x", name: "Gateway/Model-X")) == "Model X (gateway/model-x)")
        #expect(ExtensionModelFields.label(AgentModel(id: "opus[1m]", name: "Opus 5.5 (1M context)")) == "Opus 5.5 (opus[1m])")
        #expect(ExtensionModelFields.label(AgentModel(id: "claude-opus-5-5", name: "claude-opus-5-5")) == "Opus 5.5 (claude-opus-5-5)")
        #expect(ExtensionModelFields.label(AgentModel(id: "Seed Lite", name: "Seed Lite")) == "Seed Lite")
        #expect(ExtensionModelFields.findModel(Self.claude, "sonnet-latest")?.id == "sonnet")
        #expect(ExtensionModelFields.findModel(Self.claude, "claude-sonnet-5-5")?.id == "sonnet")
        // The web's lookup too: a resolved id the `default` placeholder shares, listed first, finds the placeholder.
        #expect(ExtensionModelFields.findModel(Self.claude, "claude-opus-5-5")?.id == "default")
        #expect(ExtensionModelFields.findModel(Self.claude, "typed-one") == nil)
        #expect(ExtensionModelFields.defaultModel(Self.codex)?.id == "gpt-5.5")
        // Ids are offered trimmed, each once.
        let padded = Self.catalog(#"{"agent":"claude","models":[{"id":" opus ","name":"Opus 5.5"},{"id":"opus","name":"Opus again"}]}"#)
        #expect(ExtensionModelFields.choices(padded).map(\.id) == ["opus"])
    }

    /// Every client reads model ids the same way: spec/fixtures/model-names, which the web and the hub check too.
    @Test func modelNamesReadAsEveryClientReadsThem() throws {
        let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let data = try Data(contentsOf: repo.appending(path: "spec/fixtures/model-names/names.json"))
        let fixture = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        let rows = try #require(fixture["display"] as? [[String]])
        #expect(rows.count > 40)
        for row in rows {
            #expect(ModelNames.displayName(row[0]) == row[1], "\(row[0])")
            #expect(ModelNames.contextSize(row[0]) == row[2], "\(row[0])")
        }
        let sized = ModelNames.withoutContextQualifier("Opus 5.5 (1M context)")
        #expect(sized.name == "Opus 5.5" && sized.size == "1M")
        let kept = ModelNames.withoutContextQualifier("Default (recommended)")
        #expect(kept.name == "Default (recommended)" && kept.size.isEmpty)
    }

    @Test func modelStateWarnsWithoutDroppingTheValue() {
        let loaded = ExtensionModelCatalogEntry(catalog: Self.codex)
        func warning(_ launcher: String, _ model: String, launchers: [String]? = ["claude", "codex"], _ entry: ExtensionModelCatalogEntry?) -> ExtensionModelFields.ModelWarning? {
            ExtensionModelFields.modelState(launcher: launcher, model: model, launchers: launchers, entry: entry).warning
        }
        #expect(warning("", "opus", nil) == .noLauncher)
        #expect(warning("", "", nil) == nil)
        #expect(warning("retired", "opus", nil) == .launcherMissing(launcher: "retired"))
        // Launchers not read yet: nothing is said about the launcher.
        #expect(warning("retired", "opus", launchers: nil, nil) == nil)
        #expect(warning("codex", "gpt-4.1-legacy", loaded) == .notOffered(model: "gpt-4.1-legacy", launcher: "codex"))
        #expect(warning("codex", "gpt-5.5-mini", loaded) == nil)
        // A passthrough channel takes an ID it doesn't list.
        #expect(warning("claude", "my-gateway/model", .init(catalog: Self.claude)) == nil)
        let locked = Self.catalog(#"{"agent":"claude","model_policy":"passthrough","models":[],"locked":"fixed"}"#)
        let lockedState = ExtensionModelFields.modelState(launcher: "claude", model: "opus", launchers: nil, entry: .init(catalog: locked))
        #expect(lockedState.warning == .locked(launcher: "claude") && lockedState.policy == .fixed)
        #expect(warning("claude", "opus", .init(error: "offline")) == .loadFailed(launcher: "claude"))
        // An empty error is none, as on the web.
        #expect(warning("claude", "opus", .init(error: "")) == nil)
        #expect(warning("claude", "opus", .init(loading: true)) == nil)
    }

    // MARK: Efforts

    @Test func effortStateFollowsTheModel() {
        let claude = ExtensionModelCatalogEntry(catalog: Self.claude)
        let codex = ExtensionModelCatalogEntry(catalog: Self.codex)
        let sonnet = ExtensionModelFields.effortState(launcher: "claude", model: "sonnet", effort: "xhigh", entry: claude)
        #expect(sonnet.supported == ["low", "medium", "high", "max"] && sonnet.knownModel)
        #expect(sonnet.warning == .notSupported(effort: "xhigh"))
        let haiku = ExtensionModelFields.effortState(launcher: "claude", model: "haiku", effort: "high", entry: claude)
        #expect(haiku.supported.isEmpty && haiku.warning == .modelTakesNone)
        // An empty model reads the launcher's default model.
        let codexDefault = ExtensionModelFields.effortState(launcher: "codex", model: "", effort: "", entry: codex)
        #expect(codexDefault.supported == ["low", "medium", "high", "xhigh"] && codexDefault.defaultEffort == "medium")
        // A typed model on a passthrough channel offers the runtime's levels; on a fixed one, none.
        let typed = ExtensionModelFields.effortState(launcher: "claude", model: "my-gateway/model", effort: "max", entry: claude)
        #expect(typed.supported == ExtensionModelFields.standardEfforts && !typed.knownModel && typed.warning == nil)
        let unlisted = ExtensionModelFields.effortState(launcher: "codex", model: "gpt-4.1-legacy", effort: "high", entry: codex)
        #expect(unlisted.supported.isEmpty && unlisted.warning == nil)
        // No launcher, or no list yet: nothing offered and nothing said.
        #expect(ExtensionModelFields.effortState(launcher: "", model: "opus", effort: "high", entry: claude).supported.isEmpty)
        #expect(ExtensionModelFields.effortState(launcher: "claude", model: "opus", effort: "high", entry: .init(loading: true)).warning == nil)
    }

    // MARK: Cascades

    @Test func launcherAndModelChangesClearWhatNoLongerApplies() {
        let row: [String: JSONValue] = ["target": .string("team-room"), "launcher": .string("claude"),
                                        "model": .string("opus"), "effort": .string("max")]
        let clears = { (launcher: String, catalog: LauncherModels?) in
            ExtensionModelFields.clearsAfterLauncherChange(fields: Self.rowFields, row: row, launcherField: "launcher",
                                                           newLauncher: launcher, catalog: catalog)
        }
        #expect(clears("", nil) == ["model", "effort"])
        // A fixed channel without the model: the model goes, then the effort its default model doesn't take.
        #expect(clears("codex", Self.codex) == ["model", "effort"])
        // The new list has the model and its level: both stay.
        #expect(clears("claude", Self.claude).isEmpty)
        // A passthrough channel keeps a model it doesn't list, and the runtime's levels keep the effort.
        let typedRow = row.merging(["model": .string("my-gateway/model")]) { $1 }
        #expect(ExtensionModelFields.clearsAfterLauncherChange(fields: Self.rowFields, row: typedRow, launcherField: "launcher",
                                                               newLauncher: "claude", catalog: Self.claude).isEmpty)
        // The new list is not known yet: nothing is cleared now.
        #expect(clears("codex", nil).isEmpty)

        // Sonnet takes max, so the level stays; Haiku takes none, so it goes; Sonnet doesn't take xhigh.
        let toSonnet = ExtensionModelFields.clearsAfterModelChange(fields: Self.rowFields, row: row, modelField: "model",
                                                                    launcher: "claude", newModel: "sonnet", catalog: Self.claude)
        #expect(toSonnet.isEmpty)
        let toHaiku = ExtensionModelFields.clearsAfterModelChange(fields: Self.rowFields, row: row, modelField: "model",
                                                                   launcher: "claude", newModel: "haiku", catalog: Self.claude)
        #expect(toHaiku == ["effort"])
        let xhighRow = row.merging(["effort": .string("xhigh")]) { $1 }
        #expect(ExtensionModelFields.clearsAfterModelChange(fields: Self.rowFields, row: xhighRow, modelField: "model",
                                                             launcher: "claude", newModel: "sonnet", catalog: Self.claude) == ["effort"])
        let toOpus = ExtensionModelFields.clearsAfterModelChange(fields: Self.rowFields, row: row, modelField: "model",
                                                                  launcher: "claude", newModel: "opus", catalog: Self.claude)
        #expect(toOpus.isEmpty)
        #expect(ExtensionModelFields.clearsAfterModelChange(fields: Self.rowFields, row: row, modelField: "model",
                                                             launcher: "claude", newModel: "haiku", catalog: nil).isEmpty)
    }

    @Test func referencedCatalogsCoverEveryScopeOnce() throws {
        let d = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(Self.detail().utf8))
        let atDefault = ExtensionModelFields.referencedCatalogs(fields: d.form, config: ["agent_launcher": .string("claude"), "agent_machine": .string("macbook")])
        #expect(atDefault == [ExtensionModelCatalogRef(launcher: "claude", machine: "macbook"), ExtensionModelCatalogRef(launcher: "claude")])
        let saved: [String: JSONValue] = ["agent_launcher": .string("claude"),
                                          "routes": .array([.object(["launcher": .string("codex")]), .object(["launcher": .string("codex")]), .object([:])])]
        #expect(ExtensionModelFields.referencedCatalogs(fields: d.form, config: saved)
                == [ExtensionModelCatalogRef(launcher: "claude"), ExtensionModelCatalogRef(launcher: "codex")])
    }

    @Test func siblingsReadOnlyTextAndFallBackToTheirDefault() {
        let fields = [ExtensionField(name: "launcher", type: "string", default: .string("claude"), format: "launcher"),
                      ExtensionField(name: "model", type: "string", format: "model", launcherField: "launcher")]
        #expect(ExtensionModelFields.sibling("launcher", in: ["launcher": .string(" codex ")], fields: fields) == "codex")
        // Saved but not text (null, a number): the default, as the web reads it.
        #expect(ExtensionModelFields.sibling("launcher", in: ["launcher": .null], fields: fields) == "claude")
        #expect(ExtensionModelFields.sibling("launcher", in: ["launcher": .number(1)], fields: fields) == "claude")
        #expect(ExtensionModelFields.sibling("launcher", in: [:], fields: fields) == "claude")
        // Saved empty text is a choice of none: no default.
        #expect(ExtensionModelFields.sibling("launcher", in: ["launcher": .string("")], fields: fields).isEmpty)
        #expect(ExtensionModelFields.catalogRef(model: fields[1], in: ["launcher": .null], fields: fields) == ExtensionModelCatalogRef(launcher: "claude"))
        #expect(ExtensionModelFields.text(["model": .number(5)], "model").isEmpty)
    }

    @Test func rowTitlesAndSummariesFollowTheWeb() {
        let list = ExtensionField(name: "aliases", type: "array", items: ExtensionItems(type: "object", fields: [
            ExtensionField(name: "target", type: "string"), ExtensionField(name: "prefix", type: "string"),
            ExtensionField(name: "name", type: "string"),
        ]))
        // prefix or name first, in the order declared; then the first text; then a numbered title.
        #expect(ExtensionText.entryTitle(list: list, entry: ["target": .string("t"), "prefix": .string("/alpha"), "name": .string("A")], index: 0) == "/alpha")
        #expect(ExtensionText.entryTitle(list: list, entry: ["target": .string("t"), "name": .string("A")], index: 0) == "A")
        #expect(ExtensionText.entryTitle(list: list, entry: ["target": .string("t")], index: 0) == "t")
        #expect(ExtensionText.objectRowSummary(["target": .string("team-room"), "launcher": .string(" claude"), "model": .string(""),
                                                "effort": .string("high")]) == "team-room ·  claude · \(ExtensionModelFields.effortTitle("high"))")
    }

    // MARK: The extension page

    @Test func everyDetailRequestOptsIntoObjectLists() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-model-routing/-/", json: Self.detail())
        hub.on("PUT", "/api/v1/plugins/example-model-routing/-/config", json: Self.detail())
        _ = try await hub.client.plugin("example-model-routing")
        _ = try await hub.client.setExtension("example-model-routing", config: [:])
        _ = try await hub.client.setExtension("example-model-routing", config: [:], preserveEntries: true)
        #expect(hub.sent("GET", "/api/v1/plugins/example-model-routing/-/").map { $0.query["object_lists"] } == ["1"])
        let puts = hub.sent("PUT", "/api/v1/plugins/example-model-routing/-/config")
        #expect(puts.map(\.query) == [["entry_lists": "1", "object_lists": "1"],
                                      ["entry_lists": "1", "object_lists": "1", "preserve_entries": "1"]])
    }

    @Test func objectListRowsStartFromTheDefaultsAndKeepAnExplicitEmptyList() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-model-routing/-/", json: Self.detail())
        var sent: [JSONValue] = []
        hub.on("PUT", "/api/v1/plugins/example-model-routing/-/config") { req in
            let body = try JSON.decoder.decode(JSONValue.self, from: #require(req.body))
            sent.append(body)
            // The hub answers with what it saved.
            let saved = String(decoding: try JSON.encoder.encode(body["config"] ?? .object([:])), as: UTF8.self)
            return Data(Self.detail(configJSON: saved).utf8)
        }
        let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
        await page.load()
        let routes = try #require(page.detail?.form.first { $0.name == "routes" })

        // The default row shows, and reads like a saved one, before anything is saved.
        #expect(page.objectListRows(routes).count == 1)
        #expect(page.value(["routes", "0", "model"]) == .string("sonnet"))
        #expect(page.scope(of: ["routes", "0", "model"])["launcher"] == .string("claude"))
        #expect(!page.dirty && !page.objectListClearedToEmpty(routes))

        // Editing a default row keeps the list whole.
        page.set(.string("ops"), at: ["routes", "0", "target"])
        #expect(page.draft["routes"] == .array([.object(["target": .string("ops"), "launcher": .string("claude"), "model": .string("sonnet")])]))

        // Add, then remove every row: the explicit [] stays (it turns the defaults off) and Restore defaults appears.
        page.addObjectListRow(to: "routes")
        #expect(page.objectListRows(routes).count == 2)
        let keys = try #require(page.entryKeys["routes"])
        #expect(Set(keys).count == 2)
        for key in keys { page.removeObjectListRow(from: "routes", key: key) }
        #expect(page.draft["routes"] == .array([]) && page.objectListClearedToEmpty(routes))
        #expect(await page.save())
        #expect(sent.last?["config"]?["routes"] == .array([]))
        #expect(page.draft["routes"] == .array([]) && page.objectListClearedToEmpty(routes) && !page.dirty)

        // Restore defaults takes the key out: the schema's rows are back and nothing is sent for the list.
        page.restoreObjectListDefaults("routes")
        #expect(page.draft["routes"] == nil && page.objectListRows(routes).count == 1)
        #expect(!page.objectListClearedToEmpty(routes))
        #expect(page.canSave)
        #expect(await page.save())
        #expect(sent.last?["config"] != nil && sent.last?["config"]?["routes"] == nil)
        let drawn = ExtensionModel.drawnPaths(in: page.detail?.form ?? [], draft: page.draft)
        #expect(drawn.contains("routes[0].model"))
    }

    @Test func aLauncherPickedBeforeItsListIsReadClearsOnceTheListIsIn() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-model-routing/-/",
               json: Self.detail(configJSON: #"{"agent_launcher":"claude","agent_model":"opus","agent_effort":"xhigh"}"#))
        hub.on("GET", "/api/v1/model-config/providers/launcher.claude/models", json: Self.claudeJSON)
        hub.on("GET", "/api/v1/model-config/providers/launcher.codex/models", json: Self.codexJSON)
        let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
        await page.load()
        let form = try #require(page.detail?.form)
        await page.loadModelCatalogs()
        #expect(page.modelCatalogs.entry(ExtensionModelCatalogRef(launcher: "claude"))?.catalog?.agent == "claude")
        #expect(hub.sent("GET", "/api/v1/model-config/providers/launcher.claude/models").count == 1)

        // A model the new model doesn't take a level of: the level goes.
        page.pickModel("sonnet", at: ["agent_model"], scopeFields: form)
        #expect(page.draft["agent_model"] == .string("sonnet") && page.draft["agent_effort"] == nil)

        // Codex's list isn't read yet: the launcher changes now, and the model goes once the fixed list is in.
        page.set(.string("max"), at: ["agent_effort"])
        await page.editLauncher("codex", at: ["agent_launcher"], scopeFields: form)?.value
        #expect(page.draft["agent_launcher"] == .string("codex"))
        #expect(page.draft["agent_model"] == nil && page.draft["agent_effort"] == nil)

        // In a default row, the cascade edits that row of the whole list.
        let routes = try #require(form.first { $0.name == "routes" }?.items?.fields)
        #expect(page.editLauncher("codex", at: ["routes", "0", "launcher"], scopeFields: routes) == nil)
        #expect(page.draft["routes"] == .array([.object(["target": .string("team-room"), "launcher": .string("codex")])]))
        // Clearing the launcher clears what follows it, at once.
        page.set(.string("gpt-5.5"), at: ["routes", "0", "model"])
        #expect(page.editLauncher(nil, at: ["routes", "0", "launcher"], scopeFields: routes) == nil)
        #expect(page.draft["routes"] == .array([.object(["target": .string("team-room")])]))
        #expect(hub.sent("GET", "/api/v1/model-config/providers/launcher.codex/models").count == 1)
    }

    // MARK: Launcher edits, typed numbers and row compaction

    private static func echoingHub(_ detailJSON: String) -> (FakeHub, () -> [JSONValue]) {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-model-routing/-/", json: detailJSON)
        var sent: [JSONValue] = []
        hub.on("PUT", "/api/v1/plugins/example-model-routing/-/config") { req in
            let body = try JSON.decoder.decode(JSONValue.self, from: #require(req.body))
            sent.append(body)
            // The hub answers with the detail holding what it saved.
            var detail = try #require(try JSONSerialization.jsonObject(with: Data(detailJSON.utf8)) as? [String: Any])
            detail["config"] = try JSONSerialization.jsonObject(with: JSON.encoder.encode(body["config"] ?? .object([:])))
            return try JSONSerialization.data(withJSONObject: detail)
        }
        return (hub, { sent })
    }

    @Test func aLauncherTypedWhileTheLaunchersAreUnreadClearsLikeAPickedOne() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-model-routing/-/",
               json: Self.detail(configJSON: #"{"agent_launcher":"claude","agent_model":"opus","agent_effort":"max"}"#))
        // Codex's list comes late.
        hub.onAsync("GET", "/api/v1/model-config/providers/launcher.codex/models") { _ in
            try await Task.sleep(for: .milliseconds(80))
            return Data(Self.codexJSON.utf8)
        }
        let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
        await page.load()
        let form = try #require(page.detail?.form)
        let launcher = try #require(form.first { $0.name == "agent_launcher" })
        // The hub's launchers were never read, so the field is the typed one the page draws.
        #expect(page.launchers == nil)
        page.textBinding(launcher, at: ["agent_launcher"], scopeFields: form).wrappedValue = "codex"
        #expect(page.draft["agent_launcher"] == .string("codex") && page.draft["agent_model"] == .string("opus"))
        let cascade = try #require(page.launcherCascade)
        await cascade.value
        // The fixed codex list lacks opus: the model goes, then the level its default model doesn't take.
        #expect(page.draft["agent_launcher"] == .string("codex"))
        #expect(page.draft["agent_model"] == nil && page.draft["agent_effort"] == nil)
        // Any other typed field is set as typed, and emptying it removes it.
        let target = try #require(form.first { $0.name == "routes" }?.items?.fields?.first)
        let text = page.textBinding(target, at: ["routes", "0", "target"], scopeFields: [])
        text.wrappedValue = "ops"
        #expect(page.value(["routes", "0", "target"]) == .string("ops"))
        text.wrappedValue = ""
        #expect(page.value(["routes", "0", "target"]) == nil)
    }

    @Test func theLauncherTheRowAlreadyNamesIsNoChange() async throws {
        // Rules: the same launcher, with or without its list, changes nothing and reads nothing; only other spacing of
        // it is kept as typed, still clearing nothing.
        let row: [String: JSONValue] = ["launcher": .string("codex"), "model": .string("gpt-4.1-legacy"), "effort": .string("max")]
        for list in [Self.codex, nil] as [LauncherModels?] {
            let same = ExtensionModelFields.launcherEdit("codex", field: "launcher", row: row, fields: Self.rowFields) { _ in list }
            #expect(same.updates.isEmpty && same.pending == nil)
        }
        let spaced = ExtensionModelFields.launcherEdit(" codex", field: "launcher", row: row, fields: Self.rowFields) { _ in Self.codex }
        #expect(spaced.updates == ["launcher": .string(" codex")] && spaced.pending == nil)
        let none = ExtensionModelFields.launcherEdit(nil, field: "launcher", row: ["model": .string("opus")], fields: Self.rowFields) { _ in nil }
        #expect(none.updates.isEmpty && none.pending == nil)

        // The page, picked and typed, with codex's fixed list read and not: the saved model it doesn't list and the
        // level stay, nothing waits, and the settings are unchanged.
        for loaded in [false, true] {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/plugins/example-model-routing/-/",
                   json: Self.detail(configJSON: #"{"agent_launcher":"codex","agent_model":"gpt-4.1-legacy","agent_effort":"max"}"#))
            hub.on("GET", "/api/v1/model-config/providers/launcher.codex/models", json: Self.codexJSON)
            hub.on("GET", "/api/v1/model-config/providers/launcher.claude/models", json: Self.claudeJSON)
            let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
            await page.load()
            let form = try #require(page.detail?.form)
            if loaded {
                await page.loadModelCatalogs()
                #expect(page.modelCatalogs.entry(ExtensionModelCatalogRef(launcher: "codex"))?.catalog?.isFixedModelPolicy == true)
            }
            let reads = hub.sent("GET", "/api/v1/model-config/providers/launcher.codex/models").count
            #expect(page.editLauncher("codex", at: ["agent_launcher"], scopeFields: form) == nil)
            let launcher = try #require(form.first { $0.name == "agent_launcher" })
            page.textBinding(launcher, at: ["agent_launcher"], scopeFields: form).wrappedValue = "codex"
            #expect(page.launcherCascade == nil)
            #expect(page.draft["agent_launcher"] == .string("codex"))
            #expect(page.draft["agent_model"] == .string("gpt-4.1-legacy") && page.draft["agent_effort"] == .string("max"))
            #expect(!page.dirty)
            #expect(hub.sent("GET", "/api/v1/model-config/providers/launcher.codex/models").count == reads)
            // A default row's own launcher picked again leaves the row on its defaults.
            let routes = try #require(form.first { $0.name == "routes" }?.items?.fields)
            #expect(page.editLauncher("claude", at: ["routes", "0", "launcher"], scopeFields: routes) == nil)
            #expect(page.draft["routes"] == nil && page.value(["routes", "0", "model"]) == .string("sonnet"))
        }
    }

    @Test func typedNumbersFollowRemovedRows() async throws {
        let (hub, sent) = Self.echoingHub(Self.detail(configJSON: #"{"routes":[{"target":"a"},{"target":"b"},{"target":"c"}]}"#))
        let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
        await page.load()
        let keys = try #require(page.entryKeys["routes"])
        #expect(keys.count == 3)
        page.numberText["routes[1].weight"] = "12x"
        page.numberText["routes[2].weight"] = "abc"
        page.numberText["agent_count"] = "7"
        #expect(!page.canSave)
        // The first row goes: the later rows' text moves up with them.
        page.removeObjectListRow(from: "routes", key: keys[0])
        #expect(page.numberText == ["routes[0].weight": "12x", "routes[1].weight": "abc", "agent_count": "7"])
        #expect(page.fieldError(["routes", "1", "weight"]) != nil)
        // The rows that held it go: nothing is left to block Save, and the explicit [] is sent.
        page.removeObjectListRow(from: "routes", key: keys[2])
        page.removeObjectListRow(from: "routes", key: keys[1])
        #expect(page.numberText == ["agent_count": "7"])
        #expect(page.numberProblems.isEmpty && page.canSave)
        #expect(await page.save())
        #expect(sent().last?["config"]?["routes"] == .array([]))
        // Restore defaults drops the list's typed text too.
        page.numberText["routes[0].weight"] = "x"
        page.restoreObjectListDefaults("routes")
        #expect(page.numberText["routes[0].weight"] == nil && page.numberProblems.isEmpty)

        #expect(ExtensionModel.shiftedNumberText(["accounts[0].port": "x", "accounts[1].port": "y", "accounts[10].port": "z", "accountsX": "w"],
                                          list: "accounts", removing: 0)
                == ["accounts[0].port": "y", "accounts[9].port": "z", "accountsX": "w"])
    }

    @Test func typedNumbersFollowRemovedEntries() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-entries/-/", json: #"""
        {"id": "example-entries", "name": "Example Entries", "kind": "connectors", "status": "running", "source": "installed",
         "enabled": true, "secrets": [], "permissions": [],
         "form": {"fields": [{"name": "accounts", "type": "array", "max_items": 4, "secret": {"name": "key", "title": "Key"},
           "items": {"type": "object", "fields": [{"name": "name", "type": "string"}, {"name": "port", "type": "integer"}]}}]},
         "config": {"accounts": [{"_id": "e1", "name": "One"}, {"_id": "e2", "name": "Two"}]}}
        """#)
        let page = ExtensionModel(id: "example-entries", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
        await page.load()
        page.numberText["accounts[0].port"] = "x"
        page.numberText["accounts[1].port"] = "y"
        page.removeEntry(from: "accounts", key: "e1")
        #expect(page.numberText == ["accounts[0].port": "y"])
    }

    @Test func listRowsAreSentWithoutTheirUnsetMembers() async throws {
        // The web's fixture (web/src/lib/extension-model-fields.test.ts): an empty member goes, an explicit [] stays.
        #expect(ExtensionModel.compact(["aliases": .array([])], requiredEntryLists: ["aliases"]) == ["aliases": .array([])])
        let row: JSONValue = .object(["prefix": .string("/x"), "launcher": .string("synth-fixed"), "model": .string("")])
        #expect(ExtensionModel.compact(["aliases": .array([row, .string("raw")])], requiredEntryLists: ["aliases"])
                == ["aliases": .array([.object(["prefix": .string("/x"), "launcher": .string("synth-fixed")]), .string("raw")])])

        // A default row with an empty model and a null effort: editing it sends neither member.
        let (hub, sent) = Self.echoingHub(Self.detail(configJSON: "{}",
                                                      defaultRowsJSON: #"[{"target":"team-room","launcher":"claude","model":"","effort":null}]"#))
        let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
        await page.load()
        page.set(.string("ops"), at: ["routes", "0", "target"])
        #expect(await page.save())
        #expect(sent().last?["config"] == .object(["routes": .array([.object(["target": .string("ops"), "launcher": .string("claude")])])]))

        // A saved list nobody touched goes as saved when another field changes.
        let (hub2, sent2) = Self.echoingHub(Self.detail(configJSON: #"{"routes":[{"target":"a","launcher":"claude","model":"opus"}]}"#))
        let page2 = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub2.client }, drafts: ExtensionDrafts()))
        await page2.load()
        page2.set(.string("sonnet"), at: ["agent_model"])
        #expect(await page2.save())
        #expect(sent2().last?["config"] == .object(["agent_model": .string("sonnet"),
                                                    "routes": .array([.object(["target": .string("a"), "launcher": .string("claude"), "model": .string("opus")])])]))
    }

    @Test func aRequiredListKeepsItsExplicitEmptyListAndAPlainOneDropsIt() async throws {
        for required in [true, false] {
            let (hub, sent) = Self.echoingHub(Self.detail(configJSON: #"{"routes":[{"target":"a"}]}"#, defaultRowsJSON: nil, required: required))
            let page = ExtensionModel(id: "example-model-routing", deps: .init(api: { hub.client }, drafts: ExtensionDrafts()))
            await page.load()
            let routes = try #require(page.detail?.form.first { $0.name == "routes" })
            // Without default rows there is nothing to restore.
            #expect(!page.objectListClearedToEmpty(routes))
            let key = try #require(page.entryKeys["routes"]?.first)
            // Without min_items a required list can lose its last row, as on the web; its [] is then a value.
            page.removeObjectListRow(from: "routes", key: key)
            #expect(page.objectListRows(routes).isEmpty && page.canSave)
            #expect(await page.save())
            if required {
                #expect(page.draft["routes"] == .array([]))
                #expect(sent().last?["config"] == .object(["routes": .array([])]))
            } else {
                #expect(page.draft["routes"] == nil)
                #expect(sent().last?["config"] == .object([:]))
            }
        }
    }
}
