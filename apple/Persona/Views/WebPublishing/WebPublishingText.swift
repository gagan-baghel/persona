import Foundation
import SwiftUI

/// Localized presentation helpers and formatting utilities for Web Publishing UI.
enum WebPublishingText {
    nonisolated static func formattedBytes(_ bytes: Int64) -> String {
        guard bytes > 0 else { return "0 B" }
        return ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
    }

    /// Sizes against a storage limit, counted as the hub counts them (1 MB = 1024 KB), so a 10 MiB limit reads 10 MB.
    nonisolated static func formattedQuotaBytes(_ bytes: Int64) -> String {
        guard bytes > 0 else { return "0 B" }
        return ByteCountFormatter.string(fromByteCount: bytes, countStyle: .binary)
    }

    static func filesAndSize(count: Int, bytes: Int64) -> String {
        let size = formattedBytes(bytes)
        if count == 1 {
            return String(localized: "1 file · \(size) [Web Publishing]")
        }
        return String(localized: "\(count) files · \(size) [Web Publishing]")
    }

    static func viewsCount(_ count: Int64) -> String {
        if count == 1 {
            return String(localized: "1 view [Web Publishing]")
        }
        return String(localized: "\(count) views [Web Publishing]")
    }

    static func lifetimeLabel(_ lifetime: WebPublishing.Lifetime) -> String {
        switch lifetime {
        case .oneDay: return String(localized: "1 day [Web Publishing]")
        case .sevenDays: return String(localized: "7 days [Web Publishing]")
        case .thirtyDays: return String(localized: "30 days [Web Publishing]")
        case .longTerm: return String(localized: "Long-term [Web Publishing]")
        case .keepCurrent: return String(localized: "Keep current [Web Publishing]")
        case .unknown: return String(localized: "7 days [Web Publishing]")
        }
    }

    /// The line under an update's lifetime choice (#26825): whether the page keeps its expiry, or what it changes from and
    /// to, both sides in the same form (a date, or "no expiry date" for a long-term page).
    struct ExpiryNote: Equatable {
        let text: String
        /// The expiry changes: drawn so it stands out, as the web does.
        let changes: Bool
    }

    /// Nil for a new page, which has no expiry yet. `now` is when the new lifetime would start (the publish).
    static func expiryNote(isUpdate: Bool, choice: WebPublishing.Lifetime, current: WebPublishing.CurrentExpiry,
                           now: Date = .now) -> ExpiryNote? {
        guard isUpdate else { return nil }
        let days = (try? choice.days) ?? WebPublishing.Lifetime.keepCurrent.rawValue
        if choice == .keepCurrent || days < 0 || (current == .never && choice == .longTerm) {
            switch current {
            case .on(let date):
                let when = expiryDate(date)
                return ExpiryNote(text: String(localized: "Expiry stays \(when). [Web Publishing]"), changes: false)
            case .never:
                return ExpiryNote(text: String(localized: "Stays with no expiry date. [Web Publishing]"), changes: false)
            case .unknown:
                return ExpiryNote(text: String(localized: "Keeps the page's current expiry. [Web Publishing]"), changes: false)
            }
        }
        let next: Date? = choice == .longTerm ? nil : now.addingTimeInterval(TimeInterval(days) * 86_400)
        let text: String
        switch (current, next) {
        case (.on(let from), .some(let to)):
            // Two dates of one day differ only in their time: show it.
            let time: Date.FormatStyle.TimeStyle = Calendar.current.isDate(from, inSameDayAs: to) ? .shortened : .omitted
            let fromText = expiryDate(from, time: time)
            let toText = expiryDate(to, time: time)
            text = String(localized: "Expiry changes from \(fromText) to \(toText). [Web Publishing]")
        case (.on(let from), .none):
            let fromText = expiryDate(from)
            text = String(localized: "Expiry changes from \(fromText) to no expiry date. [Web Publishing]")
        case (.never, .some(let to)):
            let toText = expiryDate(to)
            text = String(localized: "Expiry changes from no expiry date to \(toText). [Web Publishing]")
        case (.unknown, .some(let to)):
            let toText = expiryDate(to)
            text = String(localized: "Expiry changes to \(toText). [Web Publishing]")
        case (.unknown, .none), (.never, .none):
            text = String(localized: "Expiry changes to no expiry date. [Web Publishing]")
        }
        return ExpiryNote(text: text, changes: true)
    }

    /// A date in the expiry line, kept on one line (its spaces do not break), so "16 Dec 2026" never splits.
    static func expiryDate(_ date: Date, time: Date.FormatStyle.TimeStyle = .omitted) -> String {
        date.formatted(date: .abbreviated, time: time).replacingOccurrences(of: " ", with: "\u{00A0}")
    }

    /// A page that was taken down or expired meanwhile (`409 not_active`).
    static var pageNotActiveMessage: String {
        String(localized: "This page is no longer online, so it can't take a new version. Republish it first. [Web Publishing]")
    }

    static func restoreConfirmTitle(version: Int) -> String {
        String(localized: "Restore Version \(version)? [Web Publishing]")
    }

    static func restoreConfirmAction(version: Int) -> String {
        String(localized: "Restore Version \(version) [Web Publishing]")
    }

    /// What restoring does, said before it happens: a new version from the old one, at the same link.
    static func restoreConfirmMessage(version: Int, of artifact: WebPublishing.Artifact) -> String {
        let next = artifact.currentVersion + 1
        let base = String(localized: "This makes a new version, v\(next), from v\(version). The public link stays the same. [Web Publishing]")
        guard artifact.autoUpdateEnabled else { return base }
        return base + " " + String(localized: "Auto-update turns off. [Web Publishing]")
    }

    static func networkLabel(_ level: WebPublishing.NetworkLevel) -> String {
        switch level {
        case .offline: return String(localized: "Offline [Web Publishing]")
        case .open: return String(localized: "Open network [Web Publishing]")
        case .standard, .unknown: return String(localized: "Standard [Web Publishing]")
        }
    }

    static func networkHint(_ level: WebPublishing.NetworkLevel) -> String {
        switch level {
        case .offline: return String(localized: "No external requests [Web Publishing]")
        case .open: return String(localized: "Any HTTPS endpoint [Web Publishing]")
        case .standard, .unknown: return String(localized: "Images, fonts & styles only [Web Publishing]")
        }
    }

    static func networkChipLook(_ level: WebPublishing.NetworkLevel) -> Chip.Look {
        switch level {
        case .open: return .tint(Theme.softTint(Theme.caution), text: Theme.cautionText)
        case .offline: return .neutral
        case .standard, .unknown: return .tint(Theme.softTint(Theme.positive), text: Theme.positive)
        }
    }

    static func networkSymbol(_ level: WebPublishing.NetworkLevel) -> String? {
        level == .open ? Theme.Icon.allowEverything : nil
    }

    static func downloadsLabel(allowed: Bool) -> String {
        allowed
            ? String(localized: "Downloads on [Web Publishing]")
            : String(localized: "Downloads off [Web Publishing]")
    }

    static func statusLabel(for artifact: WebPublishing.Artifact) -> String {
        switch artifact.effectiveStatus {
        case .active: return String(localized: "Active [Web Publishing]")
        case .expired: return String(localized: "Expired [Web Publishing]")
        case .revoked:
            if artifact.revokedByKind == .admin {
                return String(localized: "Forced offline [Web Publishing]")
            }
            return String(localized: "Revoked [Web Publishing]")
        }
    }

    static func statusChipLook(for artifact: WebPublishing.Artifact) -> Chip.Look {
        switch artifact.effectiveStatus {
        case .active: return .tint(Theme.softTint(Theme.positive), text: Theme.positive)
        case .expired: return .tint(Theme.softTint(Theme.caution), text: Theme.cautionText)
        case .revoked: return .tint(Theme.softTint(Theme.danger), text: Theme.danger)
        }
    }

    static func fallbackReasonText(_ reason: WebPublishing.Draft.FallbackReason) -> String {
        switch reason {
        case .globallyPaused:
            return String(localized: "Web publishing is currently paused by the hub admin, so confirmation is required. [Web Publishing]")
        case .unattendedCaller:
            return String(localized: "Unattended requests cannot auto-publish, so confirmation is required. [Web Publishing]")
        case .artifactInactive:
            return String(localized: "This published page is no longer active, so confirmation is required. [Web Publishing]")
        case .autoUpdateDisabled:
            return String(localized: "Auto-update is off for this page, so confirmation is required. [Web Publishing]")
        case .conversationChanged:
            return String(localized: "This update came from a different conversation, so confirmation is required. [Web Publishing]")
        case .networkEscalated:
            return String(localized: "Network access is wider than the live page, so confirmation is required. [Web Publishing]")
        case .downloadsEscalated:
            return String(localized: "Downloads are newly enabled in this update, so confirmation is required. [Web Publishing]")
        case .secretWarning:
            return String(localized: "Possible secret-like content was detected, so confirmation is required. [Web Publishing]")
        case .autoUpdateBlocked, .unknown:
            return String(localized: "Confirmation is required before publishing this update. [Web Publishing]")
        }
    }

    enum OriginContext: Equatable, Sendable {
        case draft
        case published
    }

    static func originLine(for origin: WebPublishing.Origin, context: OriginContext) -> String? {
        guard origin.isAgentSession else { return nil }
        let session = origin.trimmedSessionTitle
        let machine = origin.trimmedMachineName
        switch (context, session, machine) {
        case (.draft, let title?, let computer?):
            return String(localized: "Drafted by Agent session \(title) on \(computer) [Web Publishing]")
        case (.draft, let title?, nil):
            return String(localized: "Drafted by Agent session \(title) [Web Publishing]")
        case (.draft, nil, let computer?):
            return String(localized: "Drafted by an Agent session on \(computer) [Web Publishing]")
        case (.draft, nil, nil):
            return String(localized: "Drafted by an Agent session [Web Publishing]")
        case (.published, let title?, let computer?):
            return String(localized: "Published by Agent session \(title) on \(computer) [Web Publishing]")
        case (.published, let title?, nil):
            return String(localized: "Published by Agent session \(title) [Web Publishing]")
        case (.published, nil, let computer?):
            return String(localized: "Published by an Agent session on \(computer) [Web Publishing]")
        case (.published, nil, nil):
            return String(localized: "Published by an Agent session [Web Publishing]")
        }
    }

    static func originTaskLine(for origin: WebPublishing.Origin) -> String? {
        guard origin.isAgentSession, let task = origin.trimmedTodoTitle else { return nil }
        return String(localized: "Task: \(task) [Web Publishing]")
    }

    static var originOpenSessionAccessibilityHint: String {
        String(localized: "Opens the originating Agent session [Web Publishing]")
    }

    static func autoUpdateOptInTitle(for origin: WebPublishing.Origin) -> String {
        if origin.isAgentSession {
            return String(localized: "Auto-update later edits from this Agent session [Web Publishing]")
        }
        return String(localized: "Auto-update later edits from this conversation [Web Publishing]")
    }

    static func autoUpdateOptInHint(for origin: WebPublishing.Origin) -> String {
        if origin.isAgentSession {
            return String(localized: "Only this exact Agent session on this computer can auto-update this page (rollback supported). Other sessions, widening network access, enabling downloads, or a secret warning will ask for confirmation again. [Web Publishing]")
        }
        return String(localized: "Each auto-update records a version you can roll back. Switching conversations, widening network access, enabling downloads, or triggering a secret warning will ask for confirmation again. [Web Publishing]")
    }

    static func versionKindLabel(_ kind: WebPublishing.Version.Kind) -> String {
        switch kind {
        case .assistantAuto: return String(localized: "Auto-update [Web Publishing]")
        case .agentAuto: return String(localized: "Agent auto-update [Web Publishing]")
        case .agentConfirmed: return String(localized: "Agent session [Web Publishing]")
        case .restore: return String(localized: "Rollback [Web Publishing]")
        case .assistantConfirmed: return String(localized: "Confirmed [Web Publishing]")
        case .owner, .unknown: return String(localized: "Owner [Web Publishing]")
        }
    }

    static func warningLine(_ warning: WebPublishing.Warning) -> String {
        if warning.kind == .secretSuspected {
            let file = warning.file ?? "index.html"
            let line = warning.line ?? 0
            return String(localized: "Possible secret in \(file):\(line) [Web Publishing]")
        }
        let detail = warning.message ?? warning.kind.rawValue
        if let file = warning.file, !file.isEmpty {
            return "\(file): \(detail)"
        }
        return detail
    }

    static func expirySummary(_ expiresAt: Date?) -> String {
        guard let expiresAt else {
            return String(localized: "Long-term [Web Publishing]")
        }
        let formatted = expiresAt.formatted(date: .abbreviated, time: .shortened)
        return String(localized: "Expires \(formatted) [Web Publishing]")
    }

    static func updatedSummary(_ updatedAt: Date) -> String {
        let formatted = updatedAt.formatted(date: .abbreviated, time: .shortened)
        return String(localized: "Updated \(formatted) [Web Publishing]")
    }

    static var linkKeyUnavailableMessage: String {
        String(localized: "Cannot decrypt the saved link because the hub's local sealing key is unavailable or changed. The page is still live; republish it to mint a new copyable link. [Web Publishing]")
    }

    static var permanentDeleteActionLabel: String {
        String(localized: "Delete Permanently [Web Publishing]")
    }

    static var permanentDeleteDialogTitle: String {
        String(localized: "Delete Published Page Permanently? [Web Publishing]")
    }

    static func permanentDeleteDialogMessage(title: String) -> String {
        let displayTitle = title.isEmpty ? String(localized: "Untitled Page [Web Publishing]") : title
        return String(localized: "Permanently delete \"\(displayTitle)\"? All versions and stored files will be removed. Deletion cannot be undone, and the link can never be published again. [Web Publishing]")
    }

    static var permanentDeletedToast: String {
        String(localized: "Published page permanently deleted [Web Publishing]")
    }

    static var permanentDeleteRevisionConflictMessage: String {
        String(localized: "This page changed or was republished elsewhere. The list has been refreshed. [Web Publishing]")
    }

    static var permanentDeleteNotRevokedMessage: String {
        String(localized: "This page is still live or not taken down yet. Take it down before deleting permanently. The list has been refreshed. [Web Publishing]")
    }

    static var permanentDeleteNotFoundMessage: String {
        String(localized: "This published page was already deleted or no longer exists. The list has been refreshed. [Web Publishing]")
    }

    static var permanentDeleteUnsupportedOnHubMessage: String {
        String(localized: "This hub does not support permanent deletion yet. Update the hub and try again. [Web Publishing]")
    }

    // MARK: Page data (#26631)

    static func stateSummary(keys: Int, bytes: Int64) -> String {
        let size = formattedBytes(bytes)
        if keys == 1 {
            return String(localized: "1 saved item · \(size) [Web Publishing]")
        }
        return String(localized: "\(keys) saved items · \(size) [Web Publishing]")
    }

    static func permanentDeleteDataWarning(keys: Int, bytes: Int64) -> String {
        let size = formattedBytes(bytes)
        if keys == 1 {
            return String(localized: "This page also keeps 1 saved item (\(size)), which is deleted with it. Export it first to keep a copy. [Web Publishing]")
        }
        return String(localized: "This page also keeps \(keys) saved items (\(size)), which are deleted with it. Export them first to keep a copy. [Web Publishing]")
    }

    /// The permanent-delete confirmation, with the saved-data warning when the page keeps data.
    static func permanentDeleteDialogMessage(for artifact: WebPublishing.Artifact) -> String {
        let message = permanentDeleteDialogMessage(title: artifact.title)
        guard artifact.hasStoredData else { return message }
        let warning = permanentDeleteDataWarning(keys: artifact.stateKeyCount ?? 0, bytes: artifact.stateBytes ?? 0)
        return message + "\n\n" + warning
    }

    static var exportDataFirstLabel: String {
        String(localized: "Export Data First [Web Publishing]")
    }

    static func stateScopeLabel(_ scope: WebPublishing.StateScope) -> String {
        switch scope {
        case .mine: return String(localized: "My Data [Web Publishing]")
        case .publicRead: return String(localized: "Public Data [Web Publishing]")
        case .guestAppend: return String(localized: "Visitors [Web Publishing]")
        }
    }

    /// What the scope shown holds; for visitors' entries, also whether the page still takes new ones.
    static func stateScopeHint(_ scope: WebPublishing.StateScope, takesGuestEntries: Bool = true) -> String {
        switch scope {
        case .mine: return String(localized: "Only you can see and change this data. [Web Publishing]")
        case .publicRead: return String(localized: "Anyone with the link can see this data. Only you can change it. [Web Publishing]")
        case .guestAppend:
            return takesGuestEntries
                ? String(localized: "Anyone with the link can add entries here and read them. Only you can delete them. [Web Publishing]")
                : String(localized: "This page no longer takes visitors' entries. The ones already added stay here to read or delete. [Web Publishing]")
        }
    }

    static func stateWriterLabel(_ writer: WebPublishing.StateWriter?) -> String? {
        switch writer {
        case .ownerPage: return String(localized: "Changed by the page [Web Publishing]")
        case .ownerApp: return String(localized: "Changed by you in Persona [Web Publishing]")
        case .assistant: return String(localized: "Changed by the assistant [Web Publishing]")
        case .guest: return stateEntryAuthorLabel(visitor: true)
        case .unknown, nil: return nil
        }
    }

    /// Who added a visitors' entry: a visitor, or the owner on their own page.
    static func stateEntryAuthorLabel(visitor: Bool) -> String {
        visitor
            ? String(localized: "Added by a visitor [Web Publishing]")
            : String(localized: "Added by you [Web Publishing]")
    }

    /// Who last changed an item; for a visitors' entry, who added it.
    static func stateItemAuthorLabel(_ item: WebPublishing.StateItem) -> String? {
        if item.scope == WebPublishing.StateScope.guestAppend.rawValue {
            return stateEntryAuthorLabel(visitor: item.isVisitorEntry)
        }
        return stateWriterLabel(item.updatedBy)
    }

    /// The page's data by scope, under This Page while visitors' entries are offered.
    static func stateUsageBreakdown(_ usage: WebPublishing.StateUsage) -> String {
        let mine = formattedQuotaBytes(usage.mineBytes)
        let shared = formattedQuotaBytes(usage.publicReadBytes)
        let visitors = formattedQuotaBytes(usage.guestAppendBytes)
        return String(localized: "Mine \(mine) · Public \(shared) · Visitors \(visitors) [Web Publishing]")
    }

    static func stateClearedToast(_ deleted: Int) -> String {
        if deleted == 1 {
            return String(localized: "Deleted 1 item [Web Publishing]")
        }
        return String(localized: "Deleted \(deleted) items [Web Publishing]")
    }

    static func stateClearTitle(_ scope: WebPublishing.StateScope) -> String {
        switch scope {
        case .mine: return String(localized: "Clear My Data… [Web Publishing]")
        case .publicRead: return String(localized: "Clear Public Data… [Web Publishing]")
        case .guestAppend: return String(localized: "Clear Entries… [Web Publishing]")
        }
    }

    static func stateClearMessage(scope: WebPublishing.StateScope, keys: Int) -> String {
        switch (scope, keys == 1) {
        case (.mine, true):
            return String(localized: "Deletes the 1 item the page keeps for you. This can't be undone. [Web Publishing]")
        case (.mine, false):
            return String(localized: "Deletes all \(keys) items the page keeps for you. This can't be undone. [Web Publishing]")
        case (.publicRead, true):
            return String(localized: "Deletes the 1 public item; visitors stop seeing it at once. This can't be undone. [Web Publishing]")
        case (.publicRead, false):
            return String(localized: "Deletes all \(keys) public items; visitors stop seeing them at once. This can't be undone. [Web Publishing]")
        case (.guestAppend, true):
            return String(localized: "Deletes the 1 entry added on the page; nobody sees it there any more. This can't be undone. [Web Publishing]")
        case (.guestAppend, false):
            return String(localized: "Deletes all \(keys) entries added on the page; nobody sees them there any more. This can't be undone. [Web Publishing]")
        }
    }

    static var signOutAllTitle: String {
        String(localized: "Sign Out of All Pages [Web Publishing]")
    }

    static var signOutAllQuestion: String {
        String(localized: "Sign Out of All Pages? [Web Publishing]")
    }
}
