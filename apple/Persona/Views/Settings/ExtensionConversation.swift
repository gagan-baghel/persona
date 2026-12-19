import Foundation
import Observation
import PersonaWire
import SwiftUI

/// Mount a presenter with `.environment(\.extensionConversationHost, host)`. Nil withdraws
/// access (for example when this installation or contribution is disabled).
@MainActor protocol ExtensionConversationHost: AnyObject {
    func presentation(for origin: ExtensionConversationOrigin) -> ExtensionConversationPresentation?
    func open(_ visit: ExtensionConversation) -> Bool
    func close(_ visit: ExtensionConversation)
}

extension EnvironmentValues {
    @Entry var extensionConversationHost: (any ExtensionConversationHost)?
}

struct ExtensionConversationOrigin: Equatable {
    struct Owner: Equatable {
        let group: String
        let manager: String
        let defaultManager: String
        let connection: ObjectIdentifier
        let generation: Int
    }

    let owner: Owner
    let plugin: String
    let ui: String
}

extension ManagerRoster {
    /// Unstamped page requests go to the default manager. Never normalize
    /// a missing, hidden or stale *named* manager back to that default.
    func conversationManager(requested: String?, shown: String?) -> String? {
        let id = requested ?? defaultID
        guard id == (shown ?? defaultID), !id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              installed.contains(where: { $0.id == id && $0.online && !$0.hidden }) else { return nil }
        return id
    }
}

extension AppModel {
    func extensionConversationOwner(group: String, manager: String?) -> ExtensionConversationOrigin.Owner? {
        guard let hub, hub.group == group, !hub.isDemo, hub.live.state == .connected,
              !hub.hello.readOnly, hub.surfaceCapabilitiesConfig == hub.config,
              !rostersKept.contains(group), let roster = managerRosters[group],
              let id = roster.conversationManager(requested: manager, shown: assistantManagerID) else { return nil }
        return .init(group: group, manager: id, defaultManager: roster.defaultID,
                     connection: ObjectIdentifier(hub.live), generation: hub.live.generation)
    }

    func openExtensionConversation(_ key: SessionKey, manager: String) -> Bool {
        guard !isDeletedConversation(key) else { return false }
        extensionOpen = nil
        openAssistantConversation(key, manager: manager)
        return true
    }
}

/// One opening, even when the same object is opened again with a new focus.
/// Only the host can supply a verified binding. No intent field is a session ID.
@MainActor @Observable final class ExtensionConversation {
    let origin: ExtensionConversationOrigin
    let intent: ExtensionConversationIntent
    var draft: String
    @ObservationIgnored private weak var page: ExtensionViewModel?
    @ObservationIgnored private var routing = false

    init(page: ExtensionViewModel, origin: ExtensionConversationOrigin,
         intent: ExtensionConversationIntent, draft: String) {
        self.page = page
        self.origin = origin
        self.intent = intent
        self.draft = draft
    }

    var isCurrent: Bool {
        guard let page, page.conversation === self else { return false }
        return page.conversationAccess?.origin == origin
    }

    /// Closes this opening cleanly from the presenter without reloading the extension page.
    func close() {
        guard let page, page.conversation === self else { return }
        page.closeConversation()
    }

    /// Validates that `row` is an exact, non-deleted, top-level Assistant conversation owned by `origin.owner`.
    /// Never inherits SideSessions parent-child permissions or crosses managers/groups.
    func validateBoundRow(_ row: Session, machine: String, session: String) -> SessionKey? {
        let owner = origin.owner
        guard isCurrent, !machine.isEmpty, !session.isEmpty else { return nil }
        let key = SessionKey(group: owner.group, machineID: machine, sessionID: session)
        guard row.key == key, row.assistant, !row.inSpace, row.deleted != true,
              (row.manager ?? owner.defaultManager) == owner.manager else { return nil }
        return key
    }

    /// Re-reads the exact Assistant row in the originating group before embedding ChatView or handing off full-screen.
    func verifyBoundSession(machine: String, session: String) async -> SessionKey? {
        let owner = origin.owner
        guard isCurrent, let page, !machine.isEmpty, !session.isEmpty,
              let api = page.deps.api(), api.sessionLookup else { return nil }
        let key = SessionKey(group: owner.group, machineID: machine, sessionID: session)
        guard let row = try? await api.manager(owner.manager).sessionListDetail(key, title: ""),
              !Task.isCancelled, isCurrent, api.sameSettingsScope(as: page.deps.api()) else { return nil }
        return validateBoundRow(row, machine: machine, session: session)
    }

    /// Called explicitly by the presenter after host-side binding resolution.
    /// Re-read the exact row in the originating group before handing it to Chat.
    func openBoundSession(machine: String, session: String) async -> Bool {
        let owner = origin.owner
        guard !routing, isCurrent, let page else { return false }
        routing = true
        defer { routing = false }
        guard let key = await verifyBoundSession(machine: machine, session: session),
              isCurrent, page.deps.openConversation(key, owner.manager) else { return false }
        page.closeConversation()
        return true
    }
}

extension ExtensionViewModel {
    /// The presenter and account used to negotiate a request must still own its result.
    struct ConversationAccess: Equatable {
        let origin: ExtensionConversationOrigin
        let host: ObjectIdentifier
        let presentation: ExtensionConversationPresentation
    }

    func access(for host: (any ExtensionConversationHost)?) -> ConversationAccess? {
        guard let host, isExtensionPage, hasValidConversationOriginIDs, let api = deps.api(),
              let owner = deps.conversationOwner(selectedManager ?? api.managerID), owner.group == api.group,
              deps.connection()?.extensionStreamFeatures?.contains("extension_ui_conversation_v1") == true else { return nil }
        let origin = ExtensionConversationOrigin(owner: owner, plugin: plugin, ui: ui)
        guard let presentation = host.presentation(for: origin) else { return nil }
        return ConversationAccess(origin: origin, host: ObjectIdentifier(host), presentation: presentation)
    }

    var conversationAccess: ConversationAccess? {
        guard visible, let mountedAccess, mountedAccess == access(for: conversationHost) else { return nil }
        return mountedAccess
    }

    func mountConversationHost(_ host: (any ExtensionConversationHost)?) {
        let next = access(for: host)
        guard next != mountedAccess || host !== conversationHost else { return }
        if mountedAccess != nil { leaveConversationPage() }
        conversationHost = host
        mountedAccess = next
        stream?.updateConversationAccess()
    }

    func closeConversation() {
        guard let previous = conversation else { return }
        conversation = nil
        previous.draft = ""
        conversationHost?.close(previous)
    }

    func presentConversation(_ intent: ExtensionConversationIntent, access: ConversationAccess?) -> Bool {
        guard let access, access == conversationAccess, let host = conversationHost else { return false }
        var draft = ""
        if let previous = conversation, previous.origin == access.origin,
           previous.intent.scope == intent.scope, previous.intent.objectRef == intent.objectRef {
            draft = previous.draft
        }
        closeConversation()
        let visit = ExtensionConversation(page: self, origin: access.origin, intent: intent, draft: draft)
        conversation = visit
        guard host.open(visit) else {
            if conversation === visit { closeConversation() }
            return false
        }
        return true
    }
}
