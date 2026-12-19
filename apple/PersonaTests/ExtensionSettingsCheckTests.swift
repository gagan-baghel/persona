import Foundation
import Testing
@testable import Persona
import PersonaWire

/// An extension's settings and secrets checked before the hub saves them (#5906): a set secret's last four characters
/// on its row, the extension's own words when it refuses a change (in the secret's sheet, under the form), and its
/// `open_url` to its own settings.
@MainActor
struct ExtensionSettingsCheckTests {
    private static func detail(secret: String) -> String {
        #"{"id":"quota-gate","name":"Quota Gate","kind":"providers","status":"running","enabled":true,"# +
        #""form":{"fields":[{"name":"gateway_url","type":"string","title":"网关地址"}]},"config":{},"# +
        #""secrets":[\#(secret)],"permissions":[]}"#
    }

    private func make(_ hub: FakeHub) -> ExtensionModel { ExtensionModel(id: "quota-gate", deps: .init(api: { hub.client })) }

    @Test func aSecretsHintDecodesAndIsOnItsRow() throws {
        let set = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(Self.detail(
            secret: #"{"name":"gateway_key","title":"Key","set":true,"hint":"7f3a"}"#).utf8)).secrets[0]
        #expect(set.hint == "7f3a")
        #expect(ExtensionText.secretState(set) == "已设置 · 末 4 位 7f3a")

        let noHint = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(Self.detail(
            secret: #"{"name":"gateway_key","title":"Key","set":true}"#).utf8)).secrets[0]
        #expect(noHint.hint == nil)
        #expect(ExtensionText.secretState(noHint) == "已设置")
        #expect(ExtensionText.secretState(ExtensionSecret(name: "k", title: "K", set: true, hint: "")) == "已设置")
        #expect(ExtensionText.secretState(ExtensionSecret(name: "k", title: "K", required: true, set: false)) == "未设置（必填）")
        #expect(ExtensionText.secretState(ExtensionSecret(name: "k", title: "K", set: false)) == "未设置")
    }

    /// The extension's check said no: its words come back for the sheet, the page shows no error, nothing changed.
    @Test func aRefusedSecretComesBackWithTheExtensionsWords() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/quota-gate/-/", json: Self.detail(secret: #"{"name":"gateway_key","title":"Key","set":false}"#))
        hub.on("PUT", "/api/v1/plugins/quota-gate/-/secrets/gateway_key") { _ in
            throw APIError(status: 400, message: "网关不认这个 Key", fields: ["code": "check_failed", "error": "网关不认这个 Key"])
        }
        let page = make(hub)
        await page.load()
        let typed = "ag-bad-key-0000-1234"
        let result = await page.setSecret("gateway_key", value: typed)
        #expect(result == .refused("网关不认这个 Key"))
        #expect(page.error == nil && page.detail?.secrets.first?.set == false)
        if case .refused(let words) = result { #expect(!words.contains(typed), "the value is never in a message") }
    }

    @Test func tooManyChecksAndMovedSettingsAreRefusalsToo() {
        for code in ["check_rate_limited", "settings_moved"] {
            #expect(ExtensionModel.refusal(APIError(status: 429, message: "稍后再试", fields: ["code": code])) == "稍后再试")
        }
        #expect(ExtensionModel.refusal(APIError(status: 400, message: " ", fields: ["code": "check_failed"])) == "扩展没有接受这次修改")
        #expect(ExtensionModel.refusal(APIError(status: 400, message: "bad", fields: ["code": "invalid_config"])) == nil)
        #expect(ExtensionModel.refusal(APIError(status: 500, message: "boom")) == nil)
    }

    /// The realtime voice extension as the hub serves it (extmgr/voice_extension.go): its Key and TTS Key, each
    /// only said to be set or not.
    private static func voice(set: Set<String> = [], config: String = "{}", needs: [String] = [], readOnly: Bool = false) -> String {
        #"{"id":"voice","name":"实时语音","kind":"voice","status":"needs_setup","source":"builtin","enabled":true,"# + // i18n-ignore: hub output
            #""needs_setup":\#(needs.isEmpty ? "null" : "[\"" + needs.joined(separator: "\",\"") + "\"]"),"read_only":\#(readOnly),"# +
            #""form":{"fields":[{"name":"url","type":"string","title":"服务地址"},{"name":"tts_url","type":"string","title":"TTS 服务地址"}]},"# + // i18n-ignore: hub output
            #""config":\#(config),"secrets":[{"name":"key","title":"API Key","set":\#(set.contains("key"))},"# +
            #"{"name":"tts_key","title":"TTS API Key","set":\#(set.contains("tts_key"))}],"permissions":[]}"#
    }

    /// A key the hub won't take before its address (400 `needs_url`): its words come back for the key's sheet, which
    /// keeps the typed key, and the page shows no error behind it; once the address is saved the same key goes
    /// through. Before, the sheet's Save did nothing and the words were only on the page under the sheet.
    @Test func aKeyBeforeItsAddressComesBackWithTheHubsWords() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/voice/-/", json: Self.voice())
        var addresses: Set<String> = []
        var keys: Set<String> = []
        let words = ["key": "先填服务地址，再设置 Key：Key 只发给这个地址", // i18n-ignore: hub output
                     "tts_key": "先填 TTS 服务地址，再设置 TTS Key：Key 只发给这个地址"] // i18n-ignore: hub output
        for (name, field) in [("key", "url"), ("tts_key", "tts_url")] {
            hub.on("PUT", "/api/v1/plugins/voice/-/secrets/\(name)") { _ in
                guard addresses.contains(field) else {
                    throw APIError(status: 400, message: words[name]!, fields: ["code": "needs_url", "error": words[name]!])
                }
                keys.insert(name)
                return Data(Self.voice(set: keys).utf8)
            }
        }
        let page = ExtensionModel(id: "voice", deps: .init(api: { hub.client }))
        await page.load()
        #expect(page.detail?.secrets.map(\.name) == ["key", "tts_key"])
        #expect(page.detail?.secrets.map(ExtensionText.secretState) == ["未设置", "未设置"])

        for (name, field) in [("key", "url"), ("tts_key", "tts_url")] {
            let typed = "sk-voice-\(name)-1234"
            let refused = await page.setSecret(name, value: typed)
            #expect(refused == .refused(words[name]!))
            #expect(page.error == nil, "the words are the sheet's, not the page's under it")
            if case .refused(let w) = refused { #expect(!w.contains(typed), "the value is never in a message") }
            #expect(await page.setSecretReference(name, reference: "op://vault/voice/\(name)") == .refused(words[name]!))

            addresses.insert(field)
            #expect(await page.setSecret(name, value: typed) == .saved)
            #expect(page.error == nil)
            #expect(page.detail?.secrets.first { $0.name == name }?.set == true)
        }
        #expect(page.detail?.secrets.map(ExtensionText.secretState) == ["已设置", "已设置"])
    }

    /// The "Still needs" line of the built-in voice extension (#28972): the hub's words name its address and Key, and
    /// no secret is marked required, so it goes by what the extension says it lacks (`/info` `setup`), never by a
    /// title: the address field first while both are missing, then the Key's sheet.
    @Test func theStillNeedsLineGoesByWhatTheExtensionLacks() throws {
        func target(set: Set<String> = [], config: String = "{}", needs: [String] = ["实时语音服务的地址和 Key"], // i18n-ignore: hub output
                    readOnly: Bool = false, setup: [String]) throws -> ExtensionSetupTarget? {
            let d = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(Self.voice(set: set, config: config, needs: needs, readOnly: readOnly).utf8))
            return ExtensionText.setupTarget(d, setup: setup)
        }
        let url = #"{"url":"wss://voice.example.com/v1/live"}"#
        #expect(try target(setup: ["url_and_key"]) == .field("url"))
        #expect(try target(setup: ["url"]) == .field("url"))
        #expect(try target(config: url, setup: ["key"]) == .secret(ExtensionSecret(name: "key", title: "API Key", set: false)))
        // what the extension said before the address was saved: what is still empty wins
        #expect(try target(config: url, setup: ["url_and_key"]) == .secret(ExtensionSecret(name: "key", title: "API Key", set: false)))
        #expect(try target(config: #"{"url":"  "}"#, setup: ["url_and_key"]) == .field("url"))
        // the hub's words alone name no secret by its title here, and none is required: the line stays text
        #expect(try target(setup: []) == nil)
        #expect(try target(setup: ["something_new"]) == nil)
        // nothing needed, or settings that are manager.json's: no target
        #expect(try target(needs: [], setup: ["url_and_key"]) == nil)
        #expect(try target(readOnly: true, setup: ["url_and_key"]) == nil)
        // a code naming only what is set: nothing to open from it
        #expect(try target(set: ["key"], config: url, setup: ["key"]) == nil)
    }

    /// Without the extension's own word, a required secret or a required field without a value is what the line opens.
    @Test func theStillNeedsLineOpensWhatIsRequired() throws {
        let detail = #"{"id":"x","name":"X","kind":"connectors","status":"needs_setup","enabled":true,"needs_setup":["…"],"# +
            #""form":{"fields":[{"name":"region","type":"string","required":true},{"name":"host","type":"string","required":true}]},"# +
            #""config":{"region":"eu"},"secrets":[{"name":"token","title":"Token","set":%@}],"permissions":[]}"#
        func target(_ token: String) throws -> ExtensionSetupTarget? {
            let d = try JSON.decoder.decode(HubExtensionDetail.self, from: Data(detail.replacingOccurrences(of: "%@", with: token).utf8))
            return ExtensionText.setupTarget(d)
        }
        #expect(try target(#"false,"required":true"#) == .secret(ExtensionSecret(name: "token", title: "Token", required: true, set: false)))
        #expect(try target("true") == .field("host"))
    }

    /// Which answers a secret's sheet shows: the extensions' refusals and the hub's own word on the secret; anything
    /// else, and these codes for a settings save, stay where they were.
    @Test func whichAnswersASecretsSheetShows() {
        func error(_ code: String?, _ words: String = "先填服务地址") -> APIError { // i18n-ignore: hub output
            APIError(status: 400, message: words, fields: code.map { ["code": $0] } ?? [:])
        }
        for code in ["needs_url", "invalid_secret", "check_failed", "check_rate_limited", "settings_moved"] {
            #expect(ExtensionModel.secretRefusal(error(code)) == "先填服务地址", "\(code)") // i18n-ignore: hub output
        }
        #expect(ExtensionModel.secretRefusal(error("needs_url", " ")) == "扩展没有接受这次修改")
        #expect(ExtensionModel.refusal(error("needs_url")) == nil, "a settings save keeps its own errors")
        #expect(ExtensionModel.secretRefusal(error("invalid_config")) == nil)
        #expect(ExtensionModel.secretRefusal(error(nil)) == nil)
        #expect(ExtensionModel.secretRefusal(APIError(status: 502, message: "hub 出错了")) == nil)
    }

    /// Any other failure is the page's error, as before.
    @Test func anotherFailureIsThePagesError() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/plugins/quota-gate/-/", json: Self.detail(secret: #"{"name":"gateway_key","title":"Key","set":false}"#))
        hub.on("PUT", "/api/v1/plugins/quota-gate/-/secrets/gateway_key") { _ in throw APIError(status: 502, message: "hub 出错了") }
        let page = make(hub)
        await page.load()
        #expect(await page.setSecret("gateway_key", value: "ag-demo-key") == .failed)
        #expect(page.error == "hub 出错了")
    }

    /// Settings the extension refused: its words under the form, the draft kept; the next save that goes through
    /// clears them.
    @Test func refusedSettingsShowUnderTheForm() async {
        let hub = FakeHub()
        let detail = Self.detail(secret: #"{"name":"gateway_key","title":"Key","set":false}"#)
        hub.on("GET", "/api/v1/plugins/quota-gate/-/", json: detail)
        var refuse = true
        hub.on("PUT", "/api/v1/plugins/quota-gate/-/config") { _ in
            if refuse { throw APIError(status: 400, message: "连不上这个网关", fields: ["code": "check_failed"]) }
            return Data(detail.replacingOccurrences(of: #""config":{}"#, with: #""config":{"gateway_url":"https://gateway.example.com"}"#).utf8)
        }
        let page = make(hub)
        await page.load()
        page.set(.string("https://nowhere.example.com"), at: ["gateway_url"])
        #expect(await page.save() == false)
        #expect(page.formError == "连不上这个网关" && page.error == nil)
        #expect(page.value(["gateway_url"]) == .string("https://nowhere.example.com"), "the draft is kept")
        refuse = false
        page.set(.string("https://gateway.example.com"), at: ["gateway_url"])
        #expect(await page.save())
        #expect(page.formError == nil)
    }

    @Test func theSettingsLinkParses() throws {
        func id(_ s: String) -> String? { URL(string: s).flatMap(ExtensionSettingsLink.extensionID) }
        #expect(id("persona://settings/extensions/quota-gate") == "quota-gate")
        #expect(id("PERSONA://Settings/extensions/quota-gate") == "quota-gate")
        #expect(id("persona://settings/extensions/a%2Fb%20c") == "a/b c", "the id is one escaped path segment")
        #expect(id("persona://settings/extensions/") == nil)
        #expect(id("persona://settings/extensions") == nil)
        #expect(id("persona://settings/extensions/a/b") == nil)
        #expect(id("persona://settings/connectors/a") == nil)
        #expect(id("persona://inbox/a/source") == nil)
        #expect(id("https://settings/extensions/a") == nil)
    }

    /// An extension may open its own settings only.
    @Test func onlyItsOwnSettingsOpen() throws {
        let own = try #require(URL(string: "persona://settings/extensions/quota-gate"))
        #expect(ExtensionViewModel.opens(own, item: nil, owner: "quota-gate"))
        #expect(!ExtensionViewModel.opens(own, item: nil, owner: "other"))
        #expect(!ExtensionViewModel.opens(own, item: nil))
        #expect(ExtensionViewModel.opens(try #require(URL(string: "https://example.com")), item: nil, owner: "quota-gate"))
    }
}
