import Foundation
import Testing
@testable import Persona
import PersonaWire

/// A personal Agent conversation's long-press Forward and Conversation Settings (#23197): the forward names who wrote
/// the message, the conversation and when, and points at the conversation rather than an Agent's session; the
/// settings find the account and its extension in the hub's source status, open the web's `/a/<id>` and the
/// extension's account page for that account.
@MainActor struct PersonalAgentConversationTests {
    private let session = PersonalAgentSession(id: "pac:agent:claude_duet:acc-1:main", source: "pac", sessionKey: "agent:claude_duet:acc-1:main",
                                               accountId: "acc-1", provider: "claude_duet", title: "Trip plans", canSend: true,
                                               unreadCount: 0, rankTimeMs: 1_800_000_000_000)

    private func message(_ role: String, _ text: String, at ms: Int64? = 1_800_000_000_000) throws -> PersonalAgentMessage {
        var object: [String: Any] = ["externalId": "m-1", "role": role, "blocks": [["type": "text", "text": text]]]
        if let ms { object["createTimeMs"] = ms }
        return try JSONDecoder().decode(PersonalAgentMessage.self, from: JSONSerialization.data(withJSONObject: object))
    }

    @Test func aReplyIsForwardedAsTheServicesWithTheConversationAndTime() throws {
        let m = try message("assistant", "Book the 9:40 train.")
        let ref = ForwardMessage.ref(m.plainText, from: PersonalAgentConversation.source(m, in: session, group: ""))
        #expect(ref.kind == ForwardMessage.kind)
        #expect(ref.text == "Book the 9:40 train.")
        #expect(ref.extra?["author"] == "Claude Duet")
        #expect(ref.extra?["role"] == "other")
        #expect(ref.extra?["chat"] == "Trip plans")
        #expect(ref.extra?["time"] == ForwardMessage.timeFormat.string(from: Date(timeIntervalSince1970: 1_800_000_000)))
        #expect(ref.extra?["machine"] == nil)
        // The conversation, escaped whole; no Agent session a tap on the card would try to open.
        #expect(ref.url == "persona://agents/pac%3Aagent%3Aclaude_duet%3Aacc-1%3Amain")
        #expect(ForwardMessage.origin(ref) == nil)
        #expect(ref.msg == "m-1")
    }

    @Test func theUsersOwnMessageIsForwardedAsMine() throws {
        let m = try message("user", "Which train?", at: nil)
        let source = PersonalAgentConversation.source(m, in: session, group: "work")
        #expect(source.role == .user)
        #expect(source.time == nil)
        #expect(source.key.group == "work") // Forward To lists that group's chats
    }

    @Test func theWebAddressIsTheConversationUnderTheHubsSubPath() {
        let url = PersonalAgentConversation.webURL(hub: URL(string: "https://hub.example.com/persona")!, id: "pac:a/b c")
        #expect(url?.absoluteString == "https://hub.example.com/persona/a/pac%3Aa%2Fb%20c")
        #expect(PersonalAgentConversation.webURL(hub: URL(string: "ftp://hub.example.com")!, id: "pac:a") == nil)
    }

    @Test func theAccountPageStateNamesTheAccount() throws {
        let state = PersonalAgentConversation.accountState("acc-1")
        let decoded = try JSONDecoder().decode([String: String].self, from: Data(state.utf8))
        #expect(decoded == ["p": "account", "a": "acc-1"])
    }

    @Test func theAccountAndExtensionComeFromTheSourceStatus() throws {
        let json = #"""
        [{"source":"other","extension":"other-ext","enabled":true,"accounts":[{"accountId":"acc-1","provider":"muse","displayName":"Not this"}]},
         {"source":"pac","extension":"personal-agent-club","enabled":true,
          "accounts":[{"accountId":"acc-1","provider":"claude_duet","displayName":"Work Claude","lastError":"Sign in again"}]}]
        """#
        let sources = try JSONDecoder().decode([PersonalAgentSourceStatus].self, from: Data(json.utf8))
        #expect(PersonalAgentConversation.account(of: session, in: sources)?.displayName == "Work Claude")
        #expect(PersonalAgentConversation.extensionID(of: session, in: sources) == "personal-agent-club")
        // An older hub names no extension: no account page is offered.
        let older = try JSONDecoder().decode([PersonalAgentSourceStatus].self, from: Data(#"[{"source":"pac","enabled":true}]"#.utf8))
        #expect(PersonalAgentConversation.extensionID(of: session, in: older) == nil)
        var bare = session
        bare.accountId = nil
        #expect(PersonalAgentConversation.account(of: bare, in: sources) == nil)
    }

    @Test func aSessionCarriesItsModelWhenTheSourceSaysOne() throws {
        let json = #"{"id":"pac:k","source":"pac","sessionKey":"k","provider":"cue","title":"T","canSend":true,"unreadCount":0,"rankTimeMs":1,"model":"cue-large"}"#
        #expect(try JSONDecoder().decode(PersonalAgentSession.self, from: Data(json.utf8)).model == "cue-large")
    }
}
