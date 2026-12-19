import Foundation
import Testing
@testable import Persona
import PersonaWire

struct ExtensionIntegerStepperTests {
    @Test func stepDecodesAndRoundTripsWithoutChangingLegacyFields() throws {
        let field = try JSON.decoder.decode(ExtensionField.self, from: Data(#"{"name":"goal","type":"integer","step":250}"#.utf8))
        #expect(field.step == 250)
        #expect(try JSON.decoder.decode(ExtensionField.self, from: JSON.encoder.encode(field)).step == 250)
        let legacy = try JSON.decoder.decode(ExtensionField.self, from: Data(#"{"name":"goal","type":"integer"}"#.utf8))
        #expect(legacy.step == nil)
        #expect(ExtensionIntegerStepper.next(legacy, current: 2100, up: true) == 2101)
        #expect(ExtensionIntegerStepper.next(legacy, current: 2100, up: false) == 2099)
    }

    @Test func stepsFromTheCurrentValueWithoutSnappingToAGrid() {
        let field = ExtensionField(name: "goal", type: "integer", step: 250)
        #expect(ExtensionIntegerStepper.next(field, current: 2100, up: true) == 2350)
        #expect(ExtensionIntegerStepper.next(field, current: 2100, up: false) == 1850)
        #expect(ExtensionIntegerStepper.next(field, current: 2_000_000_000, up: true) == 2_000_000_250)
    }

    @Test func clampsBothDirectionsAndDisablesOnlyTheBoundedDirection() {
        let field = ExtensionField(name: "goal", type: "integer", minimum: 1000, maximum: 3000, step: 250)
        #expect(ExtensionIntegerStepper.next(field, current: 2900, up: true) == 3000)
        #expect(ExtensionIntegerStepper.next(field, current: 1100, up: false) == 1000)
        #expect(!ExtensionIntegerStepper.canStep(field, current: 3000, up: true))
        #expect(ExtensionIntegerStepper.canStep(field, current: 3000, up: false))
        #expect(!ExtensionIntegerStepper.canStep(field, current: 1000, up: false))
        #expect(ExtensionIntegerStepper.canStep(field, current: 1000, up: true))
        #expect(ExtensionIntegerStepper.next(field, current: 4000, up: false) == 3000)
        #expect(ExtensionIntegerStepper.next(field, current: 0, up: true) == 1000)
    }

    @Test func fallsBackToDefaultThenRoundedMinimumThenZero() {
        var field = ExtensionField(name: "goal", type: "integer", default: .number(2100), minimum: 1000.2, maximum: 3000.8, step: 250)
        #expect(ExtensionIntegerStepper.next(field, current: nil, up: true) == 2350)
        #expect(ExtensionIntegerStepper.next(field, current: 2900, up: true) == 3000)
        #expect(ExtensionIntegerStepper.next(field, current: 1100, up: false) == 1001)
        field.default = nil
        #expect(ExtensionIntegerStepper.next(field, current: nil, up: true) == 1251)
        #expect(ExtensionIntegerStepper.next(field, current: nil, up: false) == 1001)
        field.minimum = nil
        #expect(ExtensionIntegerStepper.next(field, current: nil, up: true) == 250)
        #expect(ExtensionIntegerStepper.next(field, current: nil, up: false) == -250)
        #expect(ExtensionIntegerStepper.canStep(field, current: nil, up: true))
    }

    @MainActor @Test func typedOffGridValuesRemainValidAndAreSavedUnchanged() async throws {
        let hub = FakeHub()
        let detail = #"{"id":"goal","name":"Goal","kind":"tools","status":"running","form":{"fields":[{"name":"amount","type":"integer","minimum":0,"maximum":3000,"step":250}]},"config":{"amount":2000}}"#
        hub.on("GET", "/api/v1/plugins/goal/-/", json: detail)
        hub.on("PUT", "/api/v1/plugins/goal/-/config") { request in
            let body = try JSON.decoder.decode(JSONValue.self, from: #require(request.body))
            #expect(body == .object(["config": .object(["amount": .number(2100)])]))
            return Data(detail.replacingOccurrences(of: "2000", with: "2100").utf8)
        }
        let page = ExtensionModel(id: "goal", deps: .init(api: { hub.client }))
        await page.load()
        page.set(.number(2100), at: ["amount"])
        #expect(page.canSave)
        #expect(await page.save())
        #expect(page.value(["amount"]) == .number(2100))
    }
}

/// Settings › Extensions' logic (ExtensionsModel, ExtensionModel): what the hub sends decodes, the form's draft is edited by path and
/// saved as a whole without the emptied fields, a field the hub refuses comes back beside that field.
@MainActor
struct ExtensionsModelTests {
    private static let detail = #"""
    {"id":"example-notes","name":"Example Notes","kind":"connectors","status":"needs_setup","version":"1.2.0","source":"installed",
     "enabled":true,"contributes":{"connectors":["examplenotes"]},"needs_setup":["密钥「API Key」"],"previous_version":"1.1.0",
     "form":{"fields":[
       {"name":"base_url","type":"string","title":"服务地址","format":"uri","default":"https://notes.example.com","required":true},
       {"name":"folders","type":"array","items":{"name":"items","type":"string"}},
       {"name":"every_minutes","type":"integer","minimum":5,"default":30},
       {"name":"mode","type":"string","enum":[{"value":"fast","title":"只要新的"},{"value":"safe"}]},
       {"name":"proxy","type":"object","title":"代理","fields":[{"name":"host","type":"string"},{"name":"port","type":"integer"}]}]},
     "config":{"folders":["工作"]},
     "secrets":[{"name":"api_key","title":"API Key","required":true,"set":false}],
     "permissions":[{"key":"runs_code","title":"在运行 Persona 服务器的电脑上运行程序","detail":"…"}]}
    """#

    private func make(_ hub: FakeHub) -> ExtensionModel { ExtensionModel(id: "example-notes", deps: .init(api: { hub.client })) }

    @Test func listDecodesAndSummarizes() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins", json: #"{"plugins":[{"id":"voice","name":"语音","kind":"voice","status":"running"},"# +
               #"{"id":"example-notes","name":"Example Notes","kind":"connectors","status":"needs_setup","source":"installed","enabled":true}],"can_install":true}"#)
        let page = ExtensionsModel(deps: .init(api: { hub.client }))
        await page.load()
        #expect(page.error == nil && page.plugins?.count == 2)
        #expect(ExtensionText.listSummary(page.plugins) == "2 个 · 1 个要处理")
        #expect(page.plugins?.map(\.id) == ["example-notes", "voice"], "legacy responses sort by name")
        let voice = try #require(page.plugins?.first { $0.id == "voice" })
        #expect(ExtensionText.summary(voice) == "启动")
        #expect(ExtensionText.listSummary([]) == "没有")
    }

    /// On or off to the user (#1684): running and idle are both On, and only the detail's small print tells them apart;
    /// the other states keep their words.
    @Test func statesReadAsOnOrOff() throws {
        func plugin(_ status: String) throws -> HubExtension {
            try JSON.decoder.decode(HubExtension.self, from: Data(#"{"id":"p","name":"P","kind":"connectors","status":"\#(status)"}"#.utf8))
        }
        let words = try ["running", "stopped", "disabled", "starting", "needs_setup", "incompatible", "error", "new"].map { try ExtensionText.state(plugin($0)) }
        #expect(words == ["启动", "启动", "停用", "正在启动", "需要设置", "这台 Persona 服务器用不了", "出错了", "状态未知"])
        #expect(try ExtensionText.runNote(plugin("running")) == "正在运行")
        #expect(try ExtensionText.runNote(plugin("stopped")) == "暂未运行，用到时自动启动")
        for status in ["disabled", "starting", "needs_setup", "incompatible", "error"] {
            #expect(try ExtensionText.runNote(plugin(status)) == nil)
        }
    }

    /// A node-only extension's line is the aggregate across its machines ("Running on 2 machines"), not the idle hub
    /// process, and the hub-process small print gives way to it.
    @Test func nodeProgramStatusDrivesTheStateLine() throws {
        func plugin(_ json: String) throws -> HubExtension {
            try JSON.decoder.decode(HubExtension.self, from: Data(json.utf8))
        }
        let running = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"running","# +
            #""node_status":{"total":2,"running":2,"starting":0,"stopped":0,"offline":0,"abnormal":0}}"#)
        #expect(ExtensionText.state(running) == "在 2 台机器上运行")
        #expect(ExtensionText.runNote(running) == nil)

        let mixed = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"running","# +
            #""node_status":{"total":2,"running":1,"starting":0,"stopped":0,"offline":0,"abnormal":1}}"#)
        #expect(ExtensionText.state(mixed) == "在 1 台机器上运行 · 1 台机器异常")

        let abnormalOnly = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"error","# +
            #""node_status":{"total":2,"running":0,"starting":0,"stopped":0,"offline":1,"abnormal":1}}"#)
        #expect(ExtensionText.state(abnormalOnly) == "1 台机器异常 · 1 台机器离线")

        let starting = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"starting","# +
            #""node_status":{"total":1,"running":0,"starting":1,"stopped":0,"offline":0,"abnormal":0}}"#)
        #expect(ExtensionText.state(starting) == "正在 1 台机器上启动")

        let allStopped = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"stopped","# +
            #""node_status":{"total":2,"running":0,"starting":0,"stopped":2,"offline":0,"abnormal":0}}"#)
        #expect(ExtensionText.state(allStopped) == "2 台机器已停止")

        let allOffline = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"stopped","# +
            #""node_status":{"total":1,"running":0,"starting":0,"stopped":0,"offline":1,"abnormal":0}}"#)
        #expect(ExtensionText.state(allOffline) == "1 台机器离线")

        let stoppedAndOffline = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"stopped","# +
            #""node_status":{"total":2,"running":0,"starting":0,"stopped":1,"offline":1,"abnormal":0}}"#)
        #expect(ExtensionText.state(stoppedAndOffline) == "1 台机器已停止 · 1 台机器离线")

        let runningAndOffline = try plugin(#"{"id":"p","name":"P","kind":"connectors","status":"running","# +
            #""node_status":{"total":3,"running":2,"starting":0,"stopped":0,"offline":1,"abnormal":0}}"#)
        #expect(ExtensionText.state(runningAndOffline) == "在 2 台机器上运行 · 1 台机器离线")
    }

    @Test func detailDecodesTheForm() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-notes/-/", json: Self.detail)
        let page = make(hub)
        await page.load()
        let d = try #require(page.detail)
        #expect(d.form.map(\.name) == ["base_url", "folders", "every_minutes", "mode", "proxy"])
        #expect(d.form[0].required == true && d.form[0].default == .string("https://notes.example.com"))
        #expect(d.form[3].enum?.map(\.label) == ["只要新的", "safe"])
        #expect(d.form[4].fields?.map(\.name) == ["host", "port"])
        #expect(d.secrets.first?.set == false && d.previousVersion == "1.1.0" && !d.readOnly)
        #expect(d.plugin.needsSetup == ["密钥「API Key」"])
        #expect(page.draft == ["folders": .array([.string("工作")])] && !page.dirty)
    }

    @Test func theDraftIsSavedAsAWholeWithoutEmptiedFields() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-notes/-/", json: Self.detail)
        var sent: JSONValue?
        hub.on("PUT", "/api/v1/plugins/example-notes/-/config") { req in
            sent = try JSON.decoder.decode(JSONValue.self, from: req.body ?? Data())
            return Data(Self.detail.utf8)
        }
        let page = make(hub)
        await page.load()
        page.set(.string("db.example.com"), at: ["proxy", "host"])
        page.set(.string(""), at: ["mode"])
        page.set(nil, at: ["folders"])
        page.numberText["every_minutes"] = "1o"
        #expect(page.dirty && !page.canSave && page.fieldError(["every_minutes"]) == "要是一个数")
        page.numberText["every_minutes"] = "15"
        page.set(.number(15), at: ["every_minutes"])
        #expect(page.canSave)
        #expect(await page.save())
        #expect(sent == .object(["config": .object(["proxy": .object(["host": .string("db.example.com")]), "every_minutes": .number(15)])]))
        // An emptied group goes too.
        page.set(nil, at: ["proxy", "host"])
        #expect(page.draft["proxy"] == nil)
    }

    /// A machine's switch (format machine) is saved at once on top of what the hub has: other edits stay in the draft,
    /// unsaved, and the switch's field is not left to Save.
    @Test func aMachineSwitchIsSavedAtOnceAlone() async throws {
        let hub = FakeHub()
        let cua = #"{"id":"cua","name":"操控电脑（Cua）","kind":"computer","status":"running","enabled":true,"contributes":{"computer":["cua"]},"# +
            #""form":{"fields":[{"name":"machines","type":"array","items":{"name":"items","type":"string","format":"machine","os":["darwin"]}},"# +
            #"{"name":"confirm","type":"boolean"}]},"config":{"machines":["macbook"]},"secrets":[],"permissions":[]}"#
        hub.on("GET", "/api/v1/plugins/cua/-/", json: cua)
        var sent: JSONValue?
        hub.on("PUT", "/api/v1/plugins/cua/-/config") { req in
            sent = try JSON.decoder.decode(JSONValue.self, from: req.body ?? Data())
            return Data(cua.replacingOccurrences(of: #""machines":["macbook"]"#, with: #""machines":["macbook","studio"]"#).utf8)
        }
        let page = ExtensionModel(id: "cua", deps: .init(api: { hub.client }))
        await page.load()
        let field = try #require(page.detail?.form.first)
        #expect(field.items?.format == "machine" && field.items?.os == ["darwin"])
        page.set(.bool(true), at: ["confirm"]) // being edited, not saved
        await page.saveNow(.array([.string("macbook"), .string("studio")]), at: ["machines"])
        #expect(sent == .object(["config": .object(["machines": .array([.string("macbook"), .string("studio")])])]),
                "only the switch's field, on top of what the hub had")
        #expect(page.value(["machines"]) == .array([.string("macbook"), .string("studio")]))
        #expect(page.value(["confirm"]) == .bool(true) && page.dirty, "the other edit is still there to 保存")
    }

    /// The footer says which switches take effect at once and that the rest waits for Save.
    @Test func theFooterSaysWhatIsSavedAtOnce() {
        func field(_ name: String, _ type: String, machines: Bool = false) -> ExtensionField {
            ExtensionField(name: name, type: type, title: name == "machines" ? "能操控的电脑" : nil,
                        items: machines ? ExtensionItems(type: "string", format: "machine") : nil)
        }
        #expect(ExtensionText.saveFooter([field("url", "string")]) == String(localized: "When you're done, tap Save; the extension restarts after saving. Empty fields use the extension's defaults."))
        #expect(ExtensionText.saveFooter([field("machines", "array", machines: true)]) == nil)
        let names = ExtensionText.list([String(localized: "「\(field("machines", "array", machines: true).label)」", comment: "A field's name in quotes")])
        #expect(ExtensionText.saveFooter([field("machines", "array", machines: true), field("confirm", "boolean")]) == String(localized: "Switches in \(names) take effect right away. For the rest, tap Save when you're done; the extension restarts after saving. Empty fields use the extension's defaults."))
    }

    /// Same cases as the web's "opens from Still needs the first unset secret…" (lib/extensions.test.ts, #8853).
    @Test func theStillNeedsLineOpensTheSecretItNames() {
        let key = ExtensionSecret(name: "key", title: "API Key", set: false)
        let token = ExtensionSecret(name: "token", title: "Token", required: true, set: false)
        var setKey = key
        setKey.set = true
        // an optional secret the line names (the hub's own words for the extension)
        #expect(ExtensionText.setupSecret(needs: ["火山引擎的 API Key"], secrets: [key])?.name == "key")
        // a required one, first among those not set
        #expect(ExtensionText.setupSecret(needs: ["密钥「Token」"], secrets: [setKey, token])?.name == "token")
        #expect(ExtensionText.setupSecret(needs: ["密钥「API Key」"], secrets: [token, key])?.name == "token")
        // nothing it names is a secret here: plain text
        #expect(ExtensionText.setupSecret(needs: ["依赖「Example」还没准备好"], secrets: [key]) == nil)
        #expect(ExtensionText.setupSecret(needs: ["密钥「API Key」"], secrets: [setKey]) == nil)
        // nothing needed: no target, whatever is unset
        #expect(ExtensionText.setupSecret(needs: [], secrets: [token]) == nil)
        #expect(ExtensionText.setupSecret(needs: nil, secrets: [token]) == nil)
        #expect(ExtensionText.setupSecret(needs: ["密钥「API Key」"], secrets: []) == nil)
    }

    @Test func aRefusedFieldComesBackBesideIt() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-notes/-/", json: Self.detail)
        hub.on("PUT", "/api/v1/plugins/example-notes/-/config") { _ in
            throw APIError(status: 400, message: "proxy.port: 要是一个整数",
                           fields: ["code": "invalid_config", "field": "proxy.port", "message": "要是一个整数"])
        }
        let page = make(hub)
        await page.load()
        page.set(.number(1.5), at: ["proxy", "port"])
        #expect(await page.save() == false)
        #expect(page.fieldError(["proxy", "port"]) == "要是一个整数" && page.error == nil)
        #expect(page.value(["proxy", "port"]) == .number(1.5), "the draft is kept")
    }

    /// A failed immediate save leaves its field's refusal visible; saving that field again clears it and takes the
    /// hub's new value. Other fields' errors are not discarded by an unrelated machine switch.
    @Test func aSuccessfulMachineRetryClearsItsOldFieldError() async throws {
        let hub = FakeHub()
        let cua = #"{"id":"cua","name":"Cua","kind":"computer","status":"running","enabled":true,"# +
            #""form":{"fields":[{"name":"machines","type":"array","max_items":1,"items":{"type":"string","format":"machine"}},"# +
            #"{"name":"confirm","type":"boolean"}]},"config":{"machines":["macbook"],"confirm":false},"secrets":[],"permissions":[]}"#
        hub.on("GET", "/api/v1/plugins/cua/-/", json: cua)
        var attempts = 0
        hub.on("PUT", "/api/v1/plugins/cua/-/config") { _ in
            attempts += 1
            if attempts == 1 {
                throw APIError(status: 400, message: "machines: refused", fields: ["code": "invalid_config", "field": "machines", "message": "Choose one Mac"])
            }
            return Data(cua.replacingOccurrences(of: #""machines":["macbook"]"#, with: #""machines":["studio"]"#).utf8)
        }
        let page = ExtensionModel(id: "cua", deps: .init(api: { hub.client }))
        await page.load()
        page.set(.bool(true), at: ["confirm"]) // another unsaved edit survives both attempts
        await page.saveNow(.array([.string("macbook"), .string("studio")]), at: ["machines"])
        #expect(page.fieldError(["machines"]) == "Choose one Mac")
        #expect(page.value(["machines"]) == .array([.string("macbook")]))
        await page.saveNow(.array([.string("studio")]), at: ["machines"])
        #expect(page.fieldError(["machines"]) == nil)
        #expect(page.value(["machines"]) == .array([.string("studio")]))
        #expect(page.value(["confirm"]) == .bool(true) && page.dirty)
    }

    @Test func aSecretIsSentAndOnlyItsStateComesBack() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-notes/-/", json: Self.detail)
        var body: String?
        hub.on("PUT", "/api/v1/plugins/example-notes/-/secrets/api_key") { req in
            body = String(decoding: req.body ?? Data(), as: UTF8.self)
            return Data(Self.detail.replacingOccurrences(of: #""set":false"#, with: #""set":true"#).utf8)
        }
        let page = make(hub)
        await page.load()
        #expect(await page.setSecret("api_key", value: "   ") == .failed, "nothing to save")
        #expect(await page.setSecret("api_key", value: " k3y \n") == .saved)
        #expect(body == #"{"value":"k3y"}"#)
        #expect(page.detail?.secrets.first?.set == true)
    }

    /// A plugin with a program on computers: the field picking them, and how the program is on each (#1830).
    @Test func nodeProgramsDecodeAndSayHowTheyAre() throws {
        let json = #"""
        {"id": "example-helper", "name": "Example 助手", "kind": "providers", "status": "running", "node_machines": "computers",
         "nodes": [{"machine_id": "macbook", "version": "1.0.0", "state": "running"},
                   {"machine_id": "studio", "state": "error", "error": "exit status 3"}],
         "form": {"fields": []}, "permissions": []}
        """#
        let d = try JSONDecoder().decode(HubExtensionDetail.self, from: Data(json.utf8))
        #expect(d.nodeMachines == "computers")
        #expect(d.plugin.nodes?.map(\.machineID) == ["macbook", "studio"])
        #expect(ExtensionNodeState.status(d.plugin.nodes?[0]) == "程序在运行 · 1.0.0")
        #expect(ExtensionNodeState.status(d.plugin.nodes?[1]) == "程序出错：退出码 3")
        #expect(ExtensionNodeState.exitText("1.0.0 没有起来：exit status 3") == "1.0.0 没有起来：退出码 3")
        #expect(ExtensionNodeState.exitText("signal: killed") == "被信号结束（killed）")
        #expect(ExtensionNodeState.status(nil) == "等 Persona 服务器把程序发过去")
        #expect(ExtensionNodeState.status(ExtensionNodeState(machineID: "x", state: "outdated")).contains("Persona 太旧"))
    }


    // MARK: machine and launcher pickers (#2385)

    private static let chat = #"""
    {"id":"example-chat","name":"Example 聊天","kind":"connectors","status":"running","source":"installed","enabled":true,
     "form":{"fields":[
       {"name":"agent_machine","type":"string","format":"machine","os":["darwin","linux"],"title":"在哪台电脑上跑"},
       {"name":"proxy","type":"object","fields":[{"name":"launcher","type":"string","format":"launcher"}]},
       {"name":"mode","type":"string","format":"machine","enum":[{"value":"a"}]}]},
     "config":{"agent_machine":"old-mac"}}
    """#

    /// A string of format machine / launcher is a picker (not one with its own choices); x-os comes along.
    @Test func pickerFieldsDecode() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-chat/-/", json: Self.chat)
        hub.on("GET", "/api/v1/launchers", json: #"{"launchers":[{"name":"claude","source":"builtin"},{"name":"work_gw","source":"persona","display_name":"Work gateway"},{"name":"old_gw","source":"zshrc","hidden":true}]}"#)
        let page = ExtensionModel(id: "example-chat", deps: .init(api: { hub.client }))
        await page.load()
        let form = try #require(page.detail?.form)
        #expect(form[0].picksMachine && !form[0].picksLauncher && form[0].os == ["darwin", "linux"])
        #expect(form[1].fields?[0].picksLauncher == true)
        #expect(!form[2].picksMachine, "a field with its own choices keeps them")
        // The launchers are read once the form has a launcher field, apart from load.
        #expect(page.launchers == nil)
        await page.loadLaunchersIfNeeded()
        #expect(page.launchers?.map(\.name) == ["claude", "work_gw", "old_gw"])
        await page.loadLaunchersIfNeeded()
        #expect(hub.sent("GET", "/api/v1/launchers").count == 1, "read once")
    }

    /// A form without a launcher field never asks the hub for them (it asks every machine).
    @Test func noLauncherFieldNoLaunchers() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/example-notes/-/", json: Self.detail)
        let page = make(hub)
        await page.load()
        await page.loadLaunchersIfNeeded()
        #expect(page.launchers == nil && hub.sent("GET", "/api/v1/launchers").isEmpty)
    }

    /// The machines of the systems named, by name; the shown launchers, a differing display name with the name; a value
    /// naming none of them first, marked.
    @Test func pickerChoices() throws {
        let field = ExtensionField(name: "m", type: "string", format: "machine", os: ["darwin", "linux"])
        let machines: [(id: String, name: String, os: String?)] = [("studio", "Mac Studio", "darwin"), ("server", "服务器", "linux"), ("pc", "PC", "windows")]
        #expect(ExtensionPickerChoice.machines(field, current: "server", machines: machines).map(\.label) == ["Mac Studio", "服务器"])
        let kept = ExtensionPickerChoice.machines(field, current: "old-mac", machines: machines)
        #expect(kept.first?.value == "old-mac" && kept.first?.missing == true && kept.first?.label.contains("old-mac") == true && kept.count == 3)
        let launchers = [LauncherView(name: "claude", source: "builtin"), LauncherView(name: "work_gw", source: "persona", displayName: "Work gateway"),
                         LauncherView(name: "old_gw", source: "zshrc", hidden: true)]
        #expect(ExtensionPickerChoice.launchers(current: nil, launchers: launchers).map(\.label) == ["Claude Code (claude)", "Work gateway (work_gw)"])
        #expect(ExtensionPickerChoice.launchers(current: "old_gw", launchers: launchers).first?.missing == true, "a hidden one set stays, marked")
        #expect(ExtensionPickerChoice.launchers(current: "", launchers: launchers).count == 2)
    }
}
