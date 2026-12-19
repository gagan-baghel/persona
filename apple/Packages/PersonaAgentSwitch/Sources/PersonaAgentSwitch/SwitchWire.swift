import Foundation
import PersonaWire

public struct SwitchFailure: Equatable, Sendable {
    public let code: String?
    public let message: String?
    public let detail: String?

    public init(code: String? = nil, message: String? = nil, detail: String? = nil) {
        self.code = code
        self.message = message
        self.detail = detail
    }

    init(_ fields: AgentSwitchReplyFields) {
        self.init(code: fields.code, message: fields.error, detail: fields.detail)
    }

    // These failures come from the node's restart/rollback path after it has taken the pick.
    // Other switch refusals can leave it waiting (photos, for example).
    var droppedPick: Bool {
        switch code {
        case "switch_not_stopped", "switch_failed", "switch_failed_stopped": true
        default: false
        }
    }
}

public enum SwitchModesResult: Equatable, Sendable {
    case acknowledged(changed: Bool)
    case refused(SwitchFailure)
    case uncertain

    public init(status: Int, body: Data) {
        let fields = (try? JSONDecoder().decode(AgentSwitchReplyFields.self, from: body)) ?? .init()
        if status == 200, fields.ok == true, let changed = fields.changed {
            self = .acknowledged(changed: changed)
        } else if (400..<500).contains(status), fields.delivered == nil || fields.delivered == .some(.none) {
            self = .refused(SwitchFailure(fields))
        } else {
            self = .uncertain
        }
    }
}

public enum SwitchSendResult: Equatable, Sendable {
    case accepted(queued: Bool, waitsOnComputer: Bool)
    case kept
    case refused(SwitchFailure, restoreDraft: Bool)
    case uncertain

    /// Decode the HTTP status together with the body. An operation receipt's 202 is separate from delivery.
    public init(status: Int, body: Data) {
        guard let fields = try? JSONDecoder().decode(AgentSwitchReplyFields.self, from: body) else {
            self = .uncertain
            return
        }
        switch fields.delivered {
        case .some(.none):
            let failure = SwitchFailure(fields)
            self = .refused(failure, restoreDraft: status == 409 && failure.code?.hasPrefix("switch_") == true)
        case .later where status == 202:
            self = .kept
        case nil where status == 200 && fields.ok != false && fields.code == nil:
            self = .accepted(queued: fields.queued == true, waitsOnComputer: fields.waitsOnComputer == true)
        default:
            self = .uncertain
        }
    }
}

/// Wrap the app's existing keyed message payload so it uses the same transport encoder and operation ID.
public struct SwitchMessageBody<Body: Encodable>: Encodable {
    private let body: Body
    private let fields: AgentSwitchSendFields

    public init(_ body: Body, applySwitch: Bool) {
        self.body = body
        fields = AgentSwitchSendFields(applySwitch: applySwitch ? true : nil)
    }

    public func encode(to encoder: Encoder) throws {
        try body.encode(to: encoder)
        try fields.encode(to: encoder)
    }
}
